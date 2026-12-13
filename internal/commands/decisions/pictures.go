package decisions

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminalimage"
)

// Retain one rendered thumbnail. No file reads, network fetches, terminal
// queries, font installs or image-protocol state are needed on redraw.
type thumbnail struct {
	source, label string
	width, height int
	rows          []string
}

func (a *attachment) label() string {
	if a.path != "" {
		return readable.InlineText(filepath.Base(a.path))
	}
	if a.url == "" {
		return "Choose " + strings.ToUpper(strings.TrimPrefix(a.kind, "image/")) + " file"
	}
	return "Embedded image"
}

func (m *editor) picture(a *attachment, w, h int) []string {
	if a == nil || w < 1 || h < 2 {
		return nil
	}
	w, h = min(w, 128), min(h, 52)
	if a.url == "" {
		return []string{a.label(), "Press Enter to attach."}
	}
	if !m.color {
		return []string{a.label(), "Color preview off"}
	}
	if m.preview.source == a.url && m.preview.label == a.label() && m.preview.width == w && m.preview.height == h {
		return m.preview.rows
	}
	m.preview = thumbnail{source: a.url, label: a.label(), width: w, height: h, rows: []string{"Preview unavailable", a.label()}}
	_, data, ok := strings.Cut(a.url, ",")
	if !ok || m.out == nil {
		return m.preview.rows
	}
	img, err := terminalimage.DecodePreview(m.ctx, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	if err != nil {
		return m.preview.rows
	}
	x, y := img.Bounds().Dx(), img.Bounds().Dy()
	cw, ch := terminalimage.CellSize(m.out.Fd())
	// Check the aspect ratio before rendering. A very tall source can exceed
	// the available rows even at a single column.
	cols := int(min(int64(w), int64(h-1)*int64(ch)*int64(x)/(int64(y)*int64(cw))))
	if cols < 1 {
		return m.preview.rows
	}
	rows, err := terminalimage.PrepareRows(m.ctx, m.out, img, "blocks", cols)
	if err != nil || len(rows) >= h {
		return m.preview.rows
	}
	pad := strings.Repeat(" ", (w-cols)/2)
	for i := range rows {
		rows[i] = pad + rows[i]
	}
	m.preview.rows = append(rows, m.dim(fmt.Sprintf("%s · %d × %d", a.label(), x, y)))
	return m.preview.rows
}
