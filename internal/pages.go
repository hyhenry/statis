package internal

import (
	"bytes"
	"encoding/json"
	"html/template"
	"io/fs"
	"log"
	"net/http"
)

// Templates holds the parsed page templates (see LoadTemplates).
var Templates *template.Template

// LoadTemplates parses every *.html file in dir (the templates directory)
// with the functions in TemplateFuncs.
func LoadTemplates(dir fs.FS) (*template.Template, error) {
	return template.New("").Funcs(TemplateFuncs()).ParseFS(dir, "*.html")
}

// TemplateFuncs returns the functions available to the page templates.
func TemplateFuncs() template.FuncMap {
	return template.FuncMap{
		"asset":         AssetURL,
		"colName":       columnClass,
		"isCustomFont":  func(font string) bool { return font != "" && !IsPredefinedFont(font) },
		"normalizeFont": NormalizeFont,
		"toJSON":        WidgetConfigJSON,
	}
}

// columnClass returns Skeleton's class word for a column width of n (1-12).
func columnClass(n int) string {
	names := []string{"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}
	if n >= 1 && n <= 12 {
		return names[n]
	}
	return "four"
}

// WidgetConfigJSON encodes a widget config as a JSON object for a data
// attribute. A nil or empty config gives "{}". It returns a plain string on
// purpose: html/template then escapes quotes for the attribute and the
// browser decodes them, so dataset.config is exactly this JSON.
func WidgetConfigJSON(cfg map[string]string) (string, error) {
	if cfg == nil {
		return "{}", nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// RenderTemplate renders a page from the live config. It renders into a
// buffer so the config lock is held only briefly and a failed render never
// sends half a page.
func RenderTemplate(w http.ResponseWriter, name string) {
	ConfigMu.RLock()
	cfg := AppConfig // the config is replaced, never changed in place
	ConfigMu.RUnlock()

	var page bytes.Buffer
	if err := Templates.ExecuteTemplate(&page, name, cfg); err != nil {
		log.Printf("Template error: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page.Bytes())
}

func HandleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	RenderTemplate(w, "index.html")
}

func HandleSettings(w http.ResponseWriter, r *http.Request) {
	RenderTemplate(w, "settings.html")
}

// HandleAPIConfig returns the live config (GET) or replaces and saves it
// (PUT).
func HandleAPIConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ConfigMu.RLock()
		cfg := AppConfig
		ConfigMu.RUnlock()
		WriteJSON(w, cfg)

	case http.MethodPut:
		var cfg Config
		if err := decodeJSONBody(r, &cfg); err != nil {
			log.Printf("❌ Failed to decode config JSON: %v", err)
			http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		warning, err := UpdateConfig(cfg)
		if err != nil {
			log.Printf("❌ Failed to save config: %v", err)
			http.Error(w, "Failed to save: "+err.Error(), http.StatusInternalServerError)
			return
		}
		log.Printf("✓ Config saved")
		response := map[string]string{"status": "ok"}
		if warning != "" {
			response["warning"] = warning
		}
		WriteJSON(w, response)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
