package audiomedia

import (
	"context"
	"os"
	"testing"
)

func TestMacOutputNameUsesMediaRoute(t *testing.T) {
	data := []byte(`{"SPAudioDataType":[{"_items":[
		{"_name":"Microphone","coreaudio_default_audio_input_device":"spaudio_yes"},
		{"_name":"Alert speakers","coreaudio_default_audio_system_device":"spaudio_yes"},
		{"_name":"Headphones\u001b\n","coreaudio_default_audio_output_device":"spaudio_yes"}
	]}]}`)
	if got := macOutputName(data); got != `Headphones\u001b` {
		t.Errorf("output = %q", got)
	}
	for _, invalid := range []string{"unavailable", `{"SPAudioDataType":[{"_items":[{"_name":"Speakers"}]}]}`} {
		if got := macOutputName([]byte(invalid)); got != "" {
			t.Errorf("unknown output = %q", got)
		}
	}
}

func TestPulseOutputNameUsesDefaultSink(t *testing.T) {
	data := []byte(`[{"name":"other","description":"Laptop speakers"},{"name":"usb","description":"USB headphones"}]`)
	if got := pulseOutputName(data, "usb"); got != "USB headphones" {
		t.Errorf("output = %q", got)
	}
	if got := pulseOutputName(data, "disconnected"); got != "" {
		t.Errorf("unknown output = %q", got)
	}
}

func TestOutputNameUsesLocalPulseServer(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Linux socket paths")
	}
	for _, tc := range []struct{ server, dir, want string }{
		{"", "/run/user/1000", "unix:/run/user/1000/pulse/native"},
		{"unix:/tmp/custom", "/run/user/1000", "unix:/tmp/custom"},
		{"", "", ""},
		{"unix:relative", "/run/user/1000", ""},
		{"tcp:example.com", "/run/user/1000", ""},
		{"unix:/tmp/a tcp:example.com", "", ""},
	} {
		if got := localPulseServer(tc.server, tc.dir); got != tc.want {
			t.Errorf("server(%q, %q) = %q, want %q", tc.server, tc.dir, got, tc.want)
		}
	}
}

func TestDefaultOutputNameHonorsDriver(t *testing.T) {
	for _, tc := range []struct{ driver, want string }{
		{"dummy", "Silent output"}, {"disk", "Audio file"}, {"custom", ""},
	} {
		t.Setenv("SDL_AUDIODRIVER", tc.driver)
		if got := DefaultOutputName(context.Background()); got != tc.want {
			t.Errorf("driver %q output = %q, want %q", tc.driver, got, tc.want)
		}
	}
}

func TestDefaultOutputNameHandlesCanceledLookup(t *testing.T) {
	t.Setenv("SDL_AUDIODRIVER", "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := DefaultOutputName(ctx); got != "" {
		t.Errorf("canceled output lookup returned %q", got)
	}
}
