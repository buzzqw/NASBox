// Package i18n embeds the same translation table as the Python client, so the
// Go client can be developed in parallel without duplicating 1200+ strings.
package i18n

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
)

//go:embed strings.json
var raw []byte

var stringsByKey map[string]map[string]string

// language is the active language code ("it" or "en"). The UI writes it and
// the engine goroutines read it (T is used for log lines), so it is atomic: a
// plain string was a data race and could be read torn.
var language atomic.Value

// Current returns the active language code.
func Current() string {
	if value, ok := language.Load().(string); ok {
		return value
	}
	return "it"
}

// SetLanguage changes the language for every goroutine.
func SetLanguage(code string) { language.Store(code) }

// English reports whether English is active. The UI uses it to pick number
// and layout conventions, not to translate text.
func English() bool { return strings.EqualFold(Current(), "en") }

func init() {
	language.Store("it")
	_ = json.Unmarshal(raw, &stringsByKey)
}

// T returns a translated string, substituting {name} placeholders from vars.
func T(key string, vars map[string]any) string {
	entry := stringsByKey[key]
	lang := Current()
	if _, ok := entry[lang]; !ok {
		lang = "it"
	}
	text, ok := entry[lang]
	if !ok {
		return key
	}
	for name, value := range vars {
		text = strings.ReplaceAll(text, "{"+name+"}", fmt.Sprint(value))
	}
	return text
}
