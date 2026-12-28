package images

import (
	"context"
	"io"
	"testing"

	"github.com/urfave/cli/v3"
)

func TestPickerSetupBoolFlagCompatibility(t *testing.T) {
	for _, name := range []string{"install-picker", "uninstall-picker"} {
		for _, tt := range []struct {
			name    string
			values  []string
			want    bool
			wantErr bool
		}{
			{name: "omitted"},
			{name: "bare", values: []string{"--"}, want: true},
			{name: "empty", values: []string{"--="}, want: true},
			{name: "single dash empty", values: []string{"-="}, want: true},
			{name: "true", values: []string{"--=true"}, want: true},
			{name: "false", values: []string{"--=false"}},
			{name: "last value wins", values: []string{"--=", "--=false"}},
			{name: "invalid", values: []string{"--=invalid"}, wantErr: true},
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				args := []string{"test"}
				for _, v := range tt.values {
					prefix := "--"
					if v[1] != '-' {
						prefix = "-"
					}
					args = append(args, prefix+name+v[len(prefix):])
				}
				called := false
				command := &cli.Command{Name: "test", Writer: io.Discard, ErrWriter: io.Discard,
					Flags: []cli.Flag{&pickerSetupBoolFlag{BoolFlag: cli.BoolFlag{Name: name}}},
					Action: func(_ context.Context, cmd *cli.Command) error {
						called = true
						if got := cmd.Bool(name); got != tt.want {
							t.Errorf("value = %v, want %v", got, tt.want)
						}
						return nil
					},
				}
				err := command.Run(context.Background(), args)
				if (err != nil) != tt.wantErr {
					t.Fatalf("error = %v, want error %v", err, tt.wantErr)
				}
				if called == tt.wantErr {
					t.Fatalf("action called = %v, want %v", called, !tt.wantErr)
				}
			})
		}
	}
}
