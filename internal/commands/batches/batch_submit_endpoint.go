package batches

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-go/v4"
)

const legacyBatchVideoEndpoint = "/v1/videos"

var batchSubmitEndpoints = [...]openai.BatchNewParamsEndpoint{
	openai.BatchNewParamsEndpointV1Responses,
	openai.BatchNewParamsEndpointV1ChatCompletions,
	openai.BatchNewParamsEndpointV1Embeddings,
	openai.BatchNewParamsEndpointV1Completions,
	openai.BatchNewParamsEndpointV1Moderations,
	openai.BatchNewParamsEndpointV1ImagesGenerations,
	openai.BatchNewParamsEndpointV1ImagesEdits,
	legacyBatchVideoEndpoint, // Keep inferring the legacy endpoint for compatible servers.
}

func batchCreateEndpointUsage() string {
	var endpoints []string
	for _, endpoint := range batchSubmitEndpoints {
		if endpoint != legacyBatchVideoEndpoint {
			endpoints = append(endpoints, string(endpoint))
		}
	}
	return "Use one endpoint for the entire batch. OpenAI supports " + strings.Join(endpoints, ", ") +
		". Embedding batches allow up to 50,000 inputs. Use the legacy " + legacyBatchVideoEndpoint +
		" endpoint only with compatible servers."
}

// inferBatchSubmitEndpoint inspects the private bytes that submission uploads.
func inferBatchSubmitEndpoint(ctx context.Context, path string) (endpoint string, snapshot *batchSubmissionSnapshot, err error) {
	snapshot, err = prepareBatchSubmissionSnapshot(ctx, path)
	if err != nil {
		return "", nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, snapshot.close())
			endpoint, snapshot = "", nil
		}
	}()
	endpoint, err = inferBatchSubmitJSONL(ctx, batchRecordContextReader{ctx, io.NewSectionReader(snapshot.file, 0, snapshot.Size())})
	return endpoint, snapshot, err
}

type batchJSONLInfo struct {
	endpoint string
	requests int
}

func inferBatchSubmitJSONL(ctx context.Context, reader io.Reader) (string, error) {
	info, err := inspectBatchJSONL(ctx, reader)
	return info.endpoint, err
}

func inspectBatchJSONL(ctx context.Context, reader io.Reader) (batchJSONLInfo, error) {
	allowed := make(map[string]bool, len(batchSubmitEndpoints))
	capture := 0
	for _, endpoint := range batchSubmitEndpoints {
		allowed[string(endpoint)] = true
		// Every ASCII character may use a six-byte JSON Unicode escape.
		capture = max(capture, 6*len(endpoint)+2)
	}
	scanner := batchJSONScanner{ctx: ctx, in: bufio.NewReader(reader), out: bufio.NewWriter(io.Discard), urlCapture: capture}
	var info batchJSONLInfo
	for line := 1; ; line++ {
		err := scanner.outerSpace()
		if err == io.EOF {
			break
		}
		if err != nil {
			return batchJSONLInfo{}, err
		}
		b, err := scanner.peek()
		if err != nil {
			return batchJSONLInfo{}, err
		}
		if b == '\n' {
			if _, err := scanner.take(false); err != nil {
				return batchJSONLInfo{}, err
			}
			continue
		}
		scanner.idStart, scanner.idLength, scanner.idFields = 0, 0, 0
		scanner.url, scanner.urlFields = "", 0
		scanner.urlPath = batchEndpointPath{}
		if b != '{' {
			err = errBatchRecordJSON
		} else {
			err = scanner.value(0)
		}
		switch {
		case errors.Is(err, errBatchRecordDuplicateURL):
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "repeats url", "Keep one top-level url per request, then retry.")
		case errors.Is(err, errBatchRecordURL):
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "has a non-string url", "Set url to the request endpoint, then retry.")
		case errors.Is(err, errBatchRecordJSON), errors.Is(err, errBatchRecordID), err == io.EOF:
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "is not a valid JSON request object", "Fix the JSONL file, then retry.")
		case err != nil:
			return batchJSONLInfo{}, err
		}
		if scanner.urlFields == 0 {
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "has no top-level url", "Add the request endpoint as url, then retry.")
		}
		if !allowed[scanner.url] {
			failure := batchSubmitEndpointLineError(line, "has an unsupported url", "Check the request endpoint, or provide --endpoint explicitly for a custom endpoint.")
			if info.endpoint == "" && scanner.urlPath.valid() {
				// Validate this record's boundary before inviting an explicit endpoint.
				// Keep the original diagnostic for trailing content.
				err := scanner.outerSpace()
				if canceled := ctx.Err(); canceled != nil {
					return batchJSONLInfo{}, canceled
				}
				if err == io.EOF {
					return batchJSONLInfo{}, clihelp.MissingInput(failure)
				}
				if err == nil {
					if next, err := scanner.peek(); err == nil && next == '\n' {
						return batchJSONLInfo{}, clihelp.MissingInput(failure)
					}
				}
			}
			return batchJSONLInfo{}, failure
		}
		if info.endpoint != "" && info.endpoint != scanner.url {
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "uses a different endpoint", "Split requests into separate files, with one endpoint per batch.")
		}
		info.endpoint = scanner.url
		info.requests++
		err = scanner.outerSpace()
		if err == io.EOF {
			break
		}
		if err != nil {
			return batchJSONLInfo{}, err
		}
		b, err = scanner.take(false)
		if err != nil {
			return batchJSONLInfo{}, err
		}
		if b != '\n' {
			return batchJSONLInfo{}, batchSubmitEndpointLineError(line, "has content after its request object", "Put each JSON request on its own line, then retry.")
		}
	}
	if err := ctx.Err(); err != nil {
		return batchJSONLInfo{}, err
	}
	if info.endpoint == "" {
		return batchJSONLInfo{}, batchError("Cannot determine the batch endpoint: the input has no requests. Add JSONL requests, then retry.")
	}
	return info, nil
}

// batchEndpointPath checks a rooted URI path without retaining the decoded URL.
// It allows the same path bytes as net/url.URL.EscapedPath, including brackets.
type batchEndpointPath struct {
	prefix        uint8 // Number of initial bytes checked, up to two.
	percentDigits uint8
	invalid       bool
}

func (p *batchEndpointPath) add(b byte) {
	if p.invalid {
		return
	}
	switch p.prefix {
	case 0:
		p.prefix = 1
		p.invalid = b != '/'
		return
	case 1:
		p.prefix = 2
		if b == '/' {
			p.invalid = true
			return
		}
	}
	if p.percentDigits > 0 {
		_, valid := batchHexDigit(b)
		p.invalid = !valid
		p.percentDigits--
		return
	}
	if b == '%' {
		p.percentDigits = 2
		return
	}
	p.invalid = !(b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' ||
		strings.IndexByte("-._~/!$&'()*+,;=:@[]", b) >= 0)
}

func (p batchEndpointPath) valid() bool {
	return p.prefix > 0 && p.percentDigits == 0 && !p.invalid
}

func batchSubmitEndpointLineError(line int, problem, recovery string) error {
	return batchError(fmt.Sprintf("Cannot determine the batch endpoint: line %d %s. %s", line, problem, recovery))
}
