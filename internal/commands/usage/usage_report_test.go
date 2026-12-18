package usage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
)

func activityClient(t *testing.T, handle http.HandlerFunc) openai.Client {
	t.Helper()
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	return openai.NewClient(option.WithBaseURL(server.URL), option.WithHTTPClient(server.Client()), option.WithUnsafeAllowHTTP(),
		option.WithAdminAPIKey("synthetic-report-admin"), option.WithMaxRetries(0))
}

func TestCollectActivitiesSchedulesDistinctPages(t *testing.T) {
	for _, debug := range []bool{false, true} {
		t.Run(fmt.Sprintf("debug=%t", debug), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var calls, active atomic.Int32
			started := make(chan struct{})
			client := activityClient(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				inFlight := active.Add(1)
				defer active.Add(-1)
				if inFlight > 3 || (debug && inFlight > 1) {
					t.Errorf("too many requests in flight: %d", inFlight)
				}
				path := strings.TrimPrefix(r.URL.Path, "/organization/usage/")
				page := r.URL.Query().Get("page")
				if page != "" && page != path {
					t.Errorf("unexpected cursor for %s", path)
				}
				if r.URL.Query().Get("group_by[]") != "project_id" || r.Header.Get("X-Fixture") != "read" {
					t.Error("lost shared options")
				}
				// Both pages of the first activity must succeed before work
				// overlaps. Block the next three requests until all arrive.
				if debug || n <= 2 {
					if int(n) <= 2*len(activityNames) && strings.ReplaceAll(path, "_", "-") != activityNames[(n-1)/2] {
						t.Error("unexpected request order")
					}
				} else if n <= 5 {
					if n == 5 {
						close(started)
					}
					select {
					case <-started:
					case <-r.Context().Done():
						return
					}
				}
				w.Header().Set("Content-Type", "application/json")
				if page == "" {
					_, _ = fmt.Fprintf(w, `{"data":[],"has_more":true,"next_page":%q}`, path)
					return
				}
				_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
			})
			result := report{GroupBy: "project", StartTime: 86400, EndTime: 172800}
			// Leave spare capacity so the race detector can catch requests
			// appending per-page options into shared storage.
			opts := make([]option.RequestOption, 1, 16)
			opts[0] = option.WithHeader("X-Fixture", "read")
			err := collectActivities(ctx, client, opts, activityNames, "project_id", debug, &result)
			require.NoError(t, err)
			require.EqualValues(t, 2*len(activityNames), calls.Load())
			require.False(t, result.Partial)
			require.Len(t, result.Activities, len(activityNames))
			for i, item := range result.Activities {
				require.Equal(t, activityNames[i], item.Activity)
				require.Equal(t, "no_records", item.Status)
			}
		})
	}
}

func TestCollectActivitiesCancelsOutstandingReads(t *testing.T) {
	for _, interrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("interrupt=%t", interrupt), func(t *testing.T) {
			deadline, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			ctx, cancel := context.WithCancelCause(deadline)
			defer cancel(nil)
			var calls atomic.Int32
			stopped := make(chan struct{}, 2)
			client := activityClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch calls.Add(1) {
				case 1:
					_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
				case 2, 3:
					<-r.Context().Done()
					stopped <- struct{}{}
				case 4, 5:
					if interrupt {
						cancel(errors.New("synthetic-private"))
						return
					}
					w.Header().Set("Retry-After-Ms", "1")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = io.WriteString(w, `{"error":{"message":"synthetic-private"}}`)
				default:
					t.Error("unexpected request after cancellation")
				}
			})
			result := report{GroupBy: "project", StartTime: 86400, EndTime: 172800}
			opts := []option.RequestOption{option.WithMaxRetries(1)}
			err := collectActivities(ctx, client, opts, activityNames, "project_id", false, &result)
			if interrupt {
				require.ErrorIs(t, err, context.Canceled)
				require.EqualValues(t, 4, calls.Load())
			} else {
				require.ErrorContains(t, err, "HTTP 429")
				require.EqualValues(t, 5, calls.Load(), "expected one SDK retry before cancellation")
			}
			require.NotContains(t, err.Error(), "synthetic-private")
			require.Empty(t, result.Activities)
			for range 2 {
				select {
				case <-stopped:
				case <-time.After(5 * time.Second):
					t.Fatal("request remained open after cancellation")
				}
			}
		})
	}
}

func TestCollectActivitiesWaitsForSuccessfulAccess(t *testing.T) {
	for _, unavailable := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusNotImplemented} {
		t.Run(http.StatusText(unavailable), func(t *testing.T) {
			var calls atomic.Int32
			client := activityClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					w.WriteHeader(unavailable)
				} else {
					w.WriteHeader(http.StatusUnauthorized)
				}
				_, _ = io.WriteString(w, `{"error":{"message":"fixture"}}`)
			})
			result := report{GroupBy: "project", StartTime: 86400, EndTime: 172800}
			err := collectActivities(t.Context(), client, nil, activityNames, "project_id", false, &result)
			require.ErrorContains(t, err, "HTTP 401")
			require.EqualValues(t, 2, calls.Load())
			require.Empty(t, result.Activities)
		})
	}
}

func TestCollectActivitiesResumesParallelReadsAfterUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var calls atomic.Int32
	started := make(chan struct{})
	client := activityClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch n := calls.Add(1); {
		case n <= 2:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"fixture"}}`)
			return
		case n == 3:
			if !strings.HasSuffix(r.URL.Path, "/"+strings.ReplaceAll(activityNames[2], "-", "_")) {
				t.Error("activity order changed before access was confirmed")
			}
		case n < 6:
			select {
			case <-started:
			case <-r.Context().Done():
				return
			}
		case n == 6:
			close(started)
		}
		_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
	})
	result := report{GroupBy: "project", StartTime: 86400, EndTime: 172800}
	err := collectActivities(ctx, client, nil, activityNames[:6], "project_id", false, &result)
	require.NoError(t, err)
	require.EqualValues(t, 6, calls.Load())
	require.True(t, result.Partial)
	for i, summary := range result.Activities {
		if i < 2 {
			require.Equal(t, "unavailable", summary.Status)
		} else {
			require.Equal(t, "no_records", summary.Status)
		}
	}
}
