package images

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Empty optional settings leave model defaults to the API. Only active settings
// become command arguments, including when old drafts reopen in a newer build.
type imageStudioOptions struct {
	Fidelity      string `json:"input_fidelity,omitempty"`
	Complexity    string `json:"complexity,omitempty"`
	SVGModel      string `json:"svg_model,omitempty"`
	SVGEffort     string `json:"svg_effort,omitempty"`
	FrameCount    string `json:"frame_count,omitempty"`
	FrameDuration string `json:"frame_duration_ms,omitempty"`
	Moderation    string `json:"moderation,omitempty"`
	Partials      string `json:"partial_images,omitempty"`
	Compression   string `json:"output_compression,omitempty"`
}

func studio26(model string) bool {
	return model == "gpt-image-2.6-sunburst" || model == "gpt-image-2.6-flare"
}

func studio25(model string) bool {
	switch model {
	case "gpt-image-2.5-sunburst", "gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst-2026-09-08", "gpt-image-2.5-flare-2026-09-08":
		return true
	}
	return false
}

func (s imagePickerSettings) customDimensions() bool {
	return s.model == "gpt-image-2" || s.model == "gpt-image-2-2026-04-21" || studio25(s.model) || studio26(s.model)
}

func (s imagePickerSettings) sizeChoices() []string {
	if s.format == "gif" {
		return []string{"auto", "512x512", "384x640", "640x384"}
	}
	sizes := []string{"auto", "1024x1024", "1536x1024", "1024x1536"}
	if s.customDimensions() {
		sizes = append(sizes, "2560x1440", "3840x2160")
	}
	return sizes
}

func (s *imagePickerSettings) setStudioFormat(format string) {
	if s.format != format && (s.format == "gif" || format == "gif") {
		s.size = "auto"
	}
	s.format = format
	if format != "jpeg" && format != "webp" {
		s.Compression = ""
	}
	if format != "svg" {
		s.SVGModel, s.SVGEffort = "", ""
	}
	if format != "gif" {
		s.FrameCount, s.FrameDuration = "", ""
	}
	if format == "svg" {
		s.count = "1"
	}
	if format == "gif" || format == "svg" {
		s.Partials = ""
	}
}

func (s imagePickerSettings) fidelityChoices() []string {
	if s.editSources != "" {
		switch s.model {
		case "gpt-image-1.5":
			return []string{"", "low", "high"}
		case "gpt-image-1-mini":
			return []string{"", "low"}
		}
	}
	return nil
}

func (s *imagePickerSettings) normalizeStudioModel() {
	if !slices.Contains(s.fidelityChoices(), s.Fidelity) {
		s.Fidelity = ""
	}
	if !studio26(s.model) {
		s.Complexity = ""
		if s.format == "gif" || s.format == "svg" {
			s.setStudioFormat("png")
		}
	}
	if !s.customDimensions() && !slices.Contains(s.sizeChoices(), s.size) {
		s.size = "auto"
	}
}

func (s imagePickerSettings) appendStudioArgs(args []string) []string {
	appendOption := func(flag, value string) {
		if value != "" {
			args = append(args, flag, value)
		}
	}
	appendOption("--input-fidelity", s.Fidelity)
	appendOption("--complexity", s.Complexity)
	if s.editSources == "" {
		appendOption("--moderation", s.Moderation)
	}
	appendOption("--partial-images", s.Partials)
	if s.format == "jpeg" || s.format == "webp" {
		appendOption("--output-compression", s.Compression)
	}
	if s.format == "gif" {
		appendOption("--frame-count", s.FrameCount)
		appendOption("--frame-duration-ms", s.FrameDuration)
	}
	if s.format == "svg" && s.SVGModel != "" {
		svg := map[string]any{"model": s.SVGModel}
		if s.SVGEffort != "" {
			svg["reasoning"] = map[string]string{"effort": s.SVGEffort}
		}
		raw, _ := json.Marshal(svg)
		appendOption("--svg", string(raw))
	}
	return args
}

func (s *imagePickerSettings) restoreStudioOptions(req map[string]json.RawMessage) {
	var restored imageStudioOptions
	read := func(key string, dest *string, numeric bool) {
		if numeric {
			var value *int64
			if json.Unmarshal(req[key], &value) == nil && value != nil {
				*dest = strconv.FormatInt(*value, 10)
			}
		} else {
			_ = json.Unmarshal(req[key], dest)
		}
	}
	read("input_fidelity", &restored.Fidelity, false)
	read("moderation", &restored.Moderation, false)
	read("complexity", &restored.Complexity, false)
	read("partial_images", &restored.Partials, true)
	read("output_compression", &restored.Compression, true)
	read("frame_count", &restored.FrameCount, true)
	read("frame_duration_ms", &restored.FrameDuration, true)
	var svg struct {
		Model     string
		Reasoning struct{ Effort string }
	}
	if json.Unmarshal(req["svg"], &svg) == nil {
		restored.SVGModel, restored.SVGEffort = svg.Model, svg.Reasoning.Effort
	}
	candidate := *s
	candidate.imageStudioOptions = restored
	if candidate.validStudioOptions() {
		s.imageStudioOptions = restored
	} else {
		s.imageStudioOptions = imageStudioOptions{}
	}
}

func defaultOption(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func (m *imagePicker) studioOptionRows() []imagePickerRow {
	s := m.settings
	rows := []imagePickerRow{{id: "format", label: "File type", value: strings.ToUpper(s.format)}, {id: "template", label: "Prompt templates"}}
	row := func(id, label, fallback string) {
		rows = append(rows, imagePickerRow{id: id, label: label, value: defaultOption(m.value(id), fallback)})
	}
	if studio26(s.model) {
		row("complexity", "Complexity", "Model default")
	}
	switch s.format {
	case "svg":
		row("svg-model", "SVG author", "API default")
		if s.SVGModel != "" {
			row("svg-effort", "Author reasoning", "Model default")
		}
	case "gif":
		row("frames", "Frames", "9 (default)")
		row("duration", "Frame delay (ms)", "200 (default)")
	case "jpeg", "webp":
		row("compression", "Compression (%)", "100 (default)")
	}
	if s.editSources == "" {
		row("moderation", "Moderation", "Auto")
	} else if s.fidelityChoices() != nil {
		row("fidelity", "Input fidelity", "Model default")
	}
	if m.workspace {
		rows = append(rows, imagePickerRow{id: "attachments", label: "Attachments", value: attachmentStatus(len(s.attachments().sources))})
	}
	if s.count == "1" && s.format != "svg" && s.format != "gif" {
		row("partials", "Partial images", "None")
	}
	return append(rows, imagePickerRow{id: "back", label: "Back to settings"})
}

func (m *imagePicker) studioOptionValue(field string) string {
	s := m.settings
	switch field {
	case "svg-model":
		return s.SVGModel
	case "svg-effort":
		return s.SVGEffort
	case "frames":
		return s.FrameCount
	case "duration":
		return s.FrameDuration
	case "complexity":
		return s.Complexity
	case "fidelity":
		return s.Fidelity
	case "moderation":
		return s.Moderation
	case "partials":
		return s.Partials
	case "compression":
		return s.Compression
	}
	return ""
}

func (m *imagePicker) studioChoices(field string) []imagePickerRow {
	var values []string
	switch field {
	case "template":
		var rows []imagePickerRow
		for _, t := range studioTemplates {
			rows = append(rows, imagePickerRow{id: "choice", label: t.name, value: t.name})
		}
		return rows
	case "complexity":
		values = []string{"", "low", "medium", "high"}
	case "svg-effort":
		values = []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max"}
	case "frames":
		values = []string{""}
		for i := 2; i <= 16; i++ {
			values = append(values, strconv.Itoa(i))
		}
	case "fidelity":
		values = m.settings.fidelityChoices()
	case "moderation":
		values = []string{"", "low"}
	case "partials":
		values = []string{"", "1", "2", "3"}
	}
	rows := make([]imagePickerRow, 0, len(values))
	for _, v := range values {
		rows = append(rows, imagePickerRow{id: "choice", label: defaultOption(v, "Default"), value: v})
	}
	return rows
}

func (m *imagePicker) applyStudioOption(value string) {
	s := &m.settings
	switch m.field {
	case "complexity":
		s.Complexity = value
	case "svg-effort":
		s.SVGEffort = value
	case "frames":
		s.FrameCount = value
	case "fidelity":
		s.Fidelity = value
	case "moderation":
		s.Moderation = value
	case "partials":
		s.Partials = value
	}
}

var studioTemplates = []struct{ name, prompt string }{
	{"App mockup", "Design a mobile app screen for a neighborhood café. Include a menu, drink details, and a pickup button."},
	{"Photorealistic landscape", "Photograph an alpine lake at sunrise, with soft light, distant peaks, and reflections on the water."},
	{"Infographic", "Explain how a seed becomes a plant in a four-step infographic with illustrations and short labels."},
	{"Headshot", "Create a professional studio headshot with soft window light, a neutral background, and natural skin tones."},
	{"Poster", "Design an outdoor music festival poster. Include the event name, date, venue, and a bold illustrated headline."},
	{"Aerial view", "Show an overhead view of terraced hills and winding paths. Emphasize patterns, scale, and afternoon shadows."},
}

func (m *imagePicker) applyTemplate(name string) {
	for _, t := range studioTemplates {
		if name == t.name {
			m.focusPrompt()
			m.settings.prompt = t.prompt
			m.draft = []rune(t.prompt)
			m.cursor = len(m.draft)
			m.commandOffset = 0
			return
		}
	}
}

func studioInt(value string, min, max int64) bool {
	n, err := strconv.ParseInt(value, 10, 64)
	return err == nil && n >= min && (max < 0 || n <= max) && strconv.FormatInt(n, 10) == value
}

func (s imagePickerSettings) validStudioOptions() bool {
	if s.Fidelity != "" && !slices.Contains(s.fidelityChoices(), s.Fidelity) {
		return false
	}
	if s.Complexity != "" && (!studio26(s.model) || !slices.Contains([]string{"low", "medium", "high"}, s.Complexity)) {
		return false
	}
	if s.Moderation != "" && s.Moderation != "auto" && s.Moderation != "low" {
		return false
	}
	if s.Partials != "" && (!studioInt(s.Partials, 0, 3) || s.Partials != "0" && (s.count != "1" || s.format == "svg" || s.format == "gif")) {
		return false
	}
	if s.Compression != "" && ((s.format != "jpeg" && s.format != "webp") || !studioInt(s.Compression, 0, 100)) {
		return false
	}
	if s.FrameCount != "" && (s.format != "gif" || !studioInt(s.FrameCount, 2, 16)) {
		return false
	}
	if s.FrameDuration != "" && (s.format != "gif" || !studioInt(s.FrameDuration, 20, -1)) {
		return false
	}
	if s.SVGModel != "" && (s.format != "svg" || !studioModelID(s.SVGModel)) {
		return false
	}
	return s.SVGEffort == "" || s.SVGModel != "" && slices.Contains([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}, s.SVGEffort)
}

func studioModelID(value string) bool {
	// IDs are literal request operands and cannot contain file indirection or terminal controls.
	if value == "" || value == "null" {
		return false
	}
	for _, c := range value {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.:/", c) {
			continue
		}
		return false
	}
	return true
}

func (s imagePickerSettings) editableSize() string {
	if s.size != "auto" {
		return s.size
	}
	if s.format == "gif" {
		return "512x512"
	}
	return "1024x1024"
}

func dimensionPair(size string) (int, int, bool) {
	a, b, ok := strings.Cut(size, "x")
	if !ok || !studioInt(a, 16, 3840) || !studioInt(b, 16, 3840) {
		return 0, 0, false
	}
	w, _ := strconv.Atoi(a)
	h, _ := strconv.Atoi(b)
	return w, h, w%16 == 0 && h%16 == 0
}

func (s imagePickerSettings) validStudioSize() bool {
	if slices.Contains(s.sizeChoices(), s.size) {
		return true
	}
	w, h, ok := dimensionPair(s.size)
	if !s.customDimensions() || !ok {
		return false
	}
	return s.format == "gif" || max(w, h) <= 3*min(w, h) && w*h >= 655360 && w*h <= 8294400
}

func (m *imagePicker) dimensionRows() []imagePickerRow {
	w, h, _ := strings.Cut(m.settings.editableSize(), "x")
	link := "Off"
	if m.linkedSize != "" {
		link = "On"
	}
	return []imagePickerRow{{id: "width", label: "Width (px)", value: w}, {id: "height", label: "Height (px)", value: h}, {id: "link-size", label: "Link dimensions", value: link}, {id: "back", label: "Back to sizes"}}
}

func (m *imagePicker) changeDimension(field, value string) bool {
	if !studioInt(value, 16, 3840) {
		return false
	}
	n, _ := strconv.Atoi(value)
	w, h, _ := dimensionPair(m.settings.editableSize())
	ratioW, ratioH, linked := dimensionPair(m.linkedSize)
	if field == "width" {
		w = n
		if linked {
			h = max(16, 16*((n*ratioH+8*ratioW)/(16*ratioW)))
		}
	} else {
		h = n
		if linked {
			w = max(16, 16*((n*ratioW+8*ratioH)/(16*ratioH)))
		}
	}
	if n%16 != 0 || w > 3840 || h > 3840 {
		return false
	}
	// Permit temporarily out-of-range total area while editing both axes.
	m.settings.size = fmt.Sprintf("%dx%d", w, h)
	return true
}
