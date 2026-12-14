package audiomedia

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/openai/openai-cli/internal/readable"
)

// DefaultOutputName returns the local system playback destination, when known.
// It does not open an audio device or change the playback configuration.
func DefaultOutputName(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	driver := os.Getenv("SDL_AUDIODRIVER")
	switch driver {
	case "dummy":
		return "Silent output"
	case "disk":
		return "Audio file"
	}
	switch runtime.GOOS {
	case "darwin":
		if driver == "" || driver == "coreaudio" {
			data := outputDeviceQuery(ctx, "/usr/sbin/system_profiler", "-json", "-detailLevel", "mini", "SPAudioDataType")
			return macOutputName(data)
		}
	case "linux":
		if driver != "" && driver != "pulseaudio" {
			return ""
		}
		server := localPulseServer(os.Getenv("PULSE_SERVER"), os.Getenv("XDG_RUNTIME_DIR"))
		if server == "" {
			return ""
		}
		name := outputDeviceQuery(ctx, "pactl", "--server", server, "get-default-sink")
		sink := strings.TrimSpace(string(name))
		if sink == "" {
			return ""
		}
		data := outputDeviceQuery(ctx, "pactl", "--server", server, "--format=json", "list", "sinks")
		return pulseOutputName(data, sink)
	}
	return ""
}

func outputDeviceQuery(ctx context.Context, tool string, args ...string) []byte {
	cmd, err := helperCommand(ctx, systemHelpers(), tool, args)
	if err != nil {
		return nil
	}
	cmd.Stderr = io.Discard
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	return data
}

func macOutputName(data []byte) string {
	var report struct {
		Groups []struct {
			Devices []struct {
				Name   string `json:"_name"`
				Output string `json:"coreaudio_default_audio_output_device"`
			} `json:"_items"`
		} `json:"SPAudioDataType"`
	}
	if json.Unmarshal(data, &report) == nil {
		for _, group := range report.Groups {
			for _, device := range group.Devices {
				if device.Output == "spaudio_yes" {
					return readable.InlineText(strings.TrimSpace(device.Name))
				}
			}
		}
	}
	return ""
}

// Only query local PulseAudio servers. A configured server can be remote.
func localPulseServer(server, runtimeDir string) string {
	if server == "" && filepath.IsAbs(runtimeDir) {
		server = "unix:" + filepath.Join(runtimeDir, "pulse", "native")
	}
	if path, ok := strings.CutPrefix(server, "unix:"); ok && filepath.IsAbs(path) && strings.IndexFunc(path, unicode.IsSpace) < 0 {
		return server
	}
	return ""
}

func pulseOutputName(data []byte, sink string) string {
	var devices []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if json.Unmarshal(data, &devices) == nil {
		for _, device := range devices {
			if device.Name == sink {
				return readable.InlineText(strings.TrimSpace(device.Description))
			}
		}
	}
	return ""
}
