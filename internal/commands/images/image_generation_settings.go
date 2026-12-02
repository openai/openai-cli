package images

import (
	"errors"
	"math"

	"github.com/tidwall/gjson"
)

// Validate documented constraints after flags, JSON/YAML stdin and file values
// have been merged, before preparing files or making a generation request.
// Omitted fields and explicit nulls retain their existing API semantics. Model,
// quality, size and other option strings stay open to future API additions.
func validateImageGenerationSettings(body gjson.Result) error {
	stream := body.Get("stream")
	if stream.Type != gjson.Null && stream.Type != gjson.True && stream.Type != gjson.False {
		return errors.New("--stream must be true or false; JSON/YAML input must use a boolean or null")
	}
	count := body.Get("n")
	if count.Type != gjson.Null {
		if !imageIntegerInRange(count, 1, 10) {
			return errors.New("--count (-n) must be a whole number from 1 to 10")
		}
		if body.Get("model").String() == "dall-e-3" && count.Float() != 1 {
			return errors.New("dall-e-3 supports exactly one image; use --count 1")
		}
	}
	partial := body.Get("partial_images")
	if partial.Type != gjson.Null {
		if !imageIntegerInRange(partial, 0, 3) {
			return errors.New("--partial-images must be a whole number from 0 to 3")
		}
	}
	// Positive partials select streaming in the CLI's saving workflow. Requiring
	// stream explicitly in API-data mode is handled after output mode selection.
	if (stream.Type == gjson.True || partial.Float() > 0) && count.Type != gjson.Null && count.Float() != 1 {
		return errors.New("streaming and partial images support exactly one image; use --count 1")
	}
	if body.Get("background").String() == "transparent" && body.Get("output_format").String() == "jpeg" {
		return errors.New("JPEG does not support transparent backgrounds; use --output-format png or --output-format webp, or --background opaque")
	}
	return nil
}

func imageIntegerInRange(value gjson.Result, minimum, maximum float64) bool {
	if value.Type != gjson.Number {
		return false
	}
	n := value.Float()
	return n >= minimum && n <= maximum && math.Trunc(n) == n
}

// The public Images API has format-specific request contracts. Other providers
// can implement different formats and combinations at their own endpoints.
func validateOpenAIImageFormat(operation string, body gjson.Result) error {
	format := body.Get("output_format").String()
	present := func(field string) bool { return body.Get(field).Type != gjson.Null }
	if present("markup") && present("mask") {
		return errors.New("choose either --markup or --mask for this edit")
	}
	switch format {
	case "", "png", "jpeg", "webp", "svg", "gif":
		// An omitted output format uses the API's default raster format.
	default:
		return nil
	}
	if format != "gif" && (present("frame_count") || present("frame_duration_ms")) {
		return errors.New("--frame-count and --frame-duration-ms require --output-format gif")
	}
	if format != "svg" && present("svg") {
		return errors.New("--svg requires --output-format svg")
	}
	if format != "svg" && format != "gif" {
		return nil
	}
	if body.Get("stream").Bool() || body.Get("partial_images").Int() > 0 {
		return errors.New("GIF and SVG do not support streaming or partial images")
	}
	if present("output_compression") {
		return errors.New("omit --output-compression for GIF and SVG")
	}
	if format == "gif" {
		if present("mask") {
			return errors.New("GIF output does not support a mask")
		}
		if frames := body.Get("frame_count"); present("frame_count") && !imageIntegerInRange(frames, 2, 16) {
			return errors.New("--frame-count must be a whole number from 2 to 16")
		}
		if duration := body.Get("frame_duration_ms"); present("frame_duration_ms") && !imageIntegerInRange(duration, 20, math.MaxFloat64) {
			return errors.New("--frame-duration-ms must be a whole number of at least 20")
		}
		return nil
	}
	if operation == "edit" {
		return errors.New("SVG output is available on images generate only")
	}
	if present("n") && body.Get("n").Int() != 1 {
		return errors.New("SVG output supports exactly one image")
	}
	if present("prompt_rewriter") {
		return errors.New("omit prompt_rewriter for SVG output")
	}
	return nil
}
