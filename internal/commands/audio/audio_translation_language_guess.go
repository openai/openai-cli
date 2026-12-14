package audio

import (
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	py3langid "github.com/markusmobius/go-py3langid"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

type translationLanguageGuessMsg struct {
	session  <-chan struct{}
	language string
}

// Run at most one guess at a time for this session. Leave capture and playback
// workers independent of the detector, including its first model load.
func (m *terminalTranslationModel) queueTranslationLanguageGuess() tea.Cmd {
	if !m.started || m.languageGuessPending {
		return nil
	}
	sample := translationLanguageSample(m.state.Original)
	if sample == m.languageSample {
		return nil
	}
	m.languageSample = sample
	m.languageGuessPending = true
	ctx, session := m.ctx, m.done
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		guess := guessTranslationLanguage(sample)
		if ctx.Err() != nil {
			return nil
		}
		return translationLanguageGuessMsg{session: session, language: guess}
	}
}

// Inspect the current sentence. Keep both ends of a long sentence, so a long
// second phrase does not erase the first language. Saved captions stay intact.
func translationLanguageSample(caption string) string {
	caption = strings.TrimRightFunc(caption, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	for before := len(caption); before > 0; {
		end := strings.LastIndexAny(caption[:before], ".!?。．！？…\n")
		if end < 0 {
			break
		}
		mark, width := utf8.DecodeRuneInString(caption[end:])
		if mark == '.' || mark == '．' {
			left, _ := utf8.DecodeLastRuneInString(caption[:end])
			right, _ := utf8.DecodeRuneInString(caption[end+width:])
			if unicode.IsDigit(left) && unicode.IsDigit(right) {
				before = end
				continue
			}
		}
		caption = caption[end+width:]
		break
	}
	const sampleBytes = 256
	if len(caption) > sampleBytes {
		const gap = " … "
		end := sampleBytes / 2
		for end > 0 && !utf8.RuneStart(caption[end]) {
			end--
		}
		start := len(caption) - (sampleBytes - end - len(gap))
		for start < len(caption) && !utf8.RuneStart(caption[start]) {
			start++
		}
		if end == 0 || start == len(caption) {
			return strings.TrimSpace(caption[:end] + caption[start:])
		}
		caption = caption[:end] + gap + caption[start:]
	}
	return strings.TrimSpace(caption)
}

var translationLanguageDetector = sync.OnceValues(func() (*py3langid.Identifier, error) {
	return py3langid.NewDefaultIdentifier(py3langid.WithNormalizedProbabilities())
})

func guessTranslationLanguage(sample string) string {
	runs := translationScriptRuns(sample)
	if len(runs) == 1 {
		// A comma or a dash often marks a switch within the same script.
		clauses := strings.FieldsFunc(sample, func(r rune) bool { return strings.ContainsRune(",;:—–，；：", r) })
		if len(clauses) > 1 {
			if names := translationRunLanguages(clauses, 0.8); len(names) > 1 {
				return strings.Join(names, " + ")
			}
		}

		// Without a visible boundary, require two sufficiently long,
		// disjoint phrases. Compare the ends once per caption update.
		words := strings.Fields(sample)
		n := min(len(words)/2, 8)
		if n >= 4 {
			left := identifyTranslationPhrase(strings.Join(words[:n], " "), 0.8)
			right := identifyTranslationPhrase(strings.Join(words[len(words)-n:], " "), 0.8)
			if left != "" && right != "" && left != right {
				return left + " + " + right
			}
		}
		return identifyTranslationPhrase(sample, 0.5)
	}
	return strings.Join(translationRunLanguages(runs, 0.4), " + ")
}

func translationRunLanguages(runs []string, confidence float64) []string {
	var languages []string
	for _, run := range runs {
		name := identifyTranslationPhrase(run, confidence)
		if name != "" && !slices.Contains(languages, name) {
			languages = append(languages, name)
		}
	}
	return languages
}

// Script changes can mark a language switch even when the caption has no
// spaces. Keep Han, kana, and hangul together because Japanese and Korean can
// mix them in a single phrase. Ignore punctuation, numbers, and combining marks.
func translationScriptRuns(sample string) []string {
	var runs []string
	var script *unicode.RangeTable
	start := 0
	for i, r := range sample {
		if !unicode.IsLetter(r) || unicode.In(r, unicode.Common, unicode.Inherited) {
			continue
		}
		if script != nil && unicode.Is(script, r) {
			continue
		}
		var next *unicode.RangeTable
		switch {
		case unicode.Is(unicode.Latin, r):
			next = unicode.Latin
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			next = unicode.Han
		default:
			for _, table := range unicode.Scripts {
				if unicode.Is(table, r) {
					next = table
					break
				}
			}
		}
		if script != nil && next != script {
			runs = append(runs, strings.TrimSpace(sample[start:i]))
			start = i
		}
		script = next
	}
	return append(runs, strings.TrimSpace(sample[start:]))
}

func identifyTranslationPhrase(sample string, confidence float64) string {
	// Isolated greetings have too few n-grams for the text model. Match the
	// entire phrase, so a partial word or a name containing it cannot match.
	word := strings.TrimFunc(sample, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
	switch strings.ToLower(word) {
	case "hola", "gracias":
		return "Spanish"
	case "hello", "thanks":
		return "English"
	case "bonjour", "merci":
		return "French"
	case "你好", "您好":
		return "Chinese"
	}
	letters := 0
	compact := false
	for _, r := range sample {
		if unicode.IsLetter(r) {
			letters++
			compact = compact || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		}
	}
	if letters < 10 {
		if !compact || letters < 3 {
			return ""
		}
		// Short East Asian phrases can carry strong evidence. A single Han
		// character or an uncertain proper name does not establish a language.
		confidence = max(confidence, 0.85)
	}
	detector, err := translationLanguageDetector()
	if err != nil {
		return ""
	}
	guess, err := detector.IdentifyString(sample)
	if err != nil || guess.Score < confidence || guess.Language == "und" || guess.Language == "zxx" {
		return ""
	}
	// At a script switch, allow a shorter phrase when the leading language
	// clearly outranks its closest rival. Skip names and isolated words.
	if guess.Score < 0.5 {
		if len(strings.Fields(sample)) < 4 {
			return ""
		}
		ranked, err := detector.RankString(sample)
		if err != nil || len(ranked) < 2 || guess.Score < 3*ranked[1].Score {
			return ""
		}
	}
	tag, err := language.Parse(guess.Language)
	if err != nil {
		return ""
	}
	return display.English.Languages().Name(tag)
}
