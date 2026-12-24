package internal

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"
)

// Config represents the main configuration structure
type Config struct {
	Title    string    `yaml:"title" json:"title"`
	Subtitle string    `yaml:"subtitle" json:"subtitle"`
	Theme    Theme     `yaml:"theme" json:"theme"`
	Layout   Layout    `yaml:"layout" json:"layout"`
	Services []Section `yaml:"services" json:"services"`
	Widgets  []Widget  `yaml:"widgets" json:"widgets"`
}

type Layout struct {
	WidgetColumns  int `yaml:"widget_columns" json:"widget_columns"`
	ServiceColumns int `yaml:"service_columns" json:"service_columns"`
	CardsPerRow    int `yaml:"cards_per_row" json:"cards_per_row"`
}

type Theme struct {
	PrimaryColor    string `yaml:"primary_color" json:"primary_color"`
	SecondaryColor  string `yaml:"secondary_color" json:"secondary_color"`
	BackgroundColor string `yaml:"background_color" json:"background_color"`
	CardColor       string `yaml:"card_color" json:"card_color"`
	TextColor       string `yaml:"text_color" json:"text_color"`
	FontFamily      string `yaml:"font_family" json:"font_family"`
	Favicon         string `yaml:"favicon" json:"favicon"`           // Path to favicon image (auto-populated if favicon_name is set)
	FaviconName     string `yaml:"favicon_name" json:"favicon_name"` // Dashboard icon name for favicon - auto-downloads on config load
}

type Section struct {
	Name  string `yaml:"name" json:"name"`
	Items []Item `yaml:"items" json:"items"`
}

type Item struct {
	Name        string `yaml:"name" json:"name"`
	URL         string `yaml:"url" json:"url"`
	Icon        string `yaml:"icon" json:"icon"`           // URL to icon image
	IconName    string `yaml:"icon_name" json:"icon_name"` // Dashboard icon name (e.g., "opnsense", "portainer-dark") - auto-downloads on config load
	IconText    string `yaml:"icon_text" json:"icon_text"` // Emoji or text fallback
	Description string `yaml:"description" json:"description"`
	Target      string `yaml:"target" json:"target"` // _blank, _self, etc.
}

type Widget struct {
	Type   string            `yaml:"type" json:"type"` // uptime-kuma, iframe, weather, etc.
	Title  string            `yaml:"title" json:"title"`
	Config map[string]string `yaml:"config" json:"config"` // Widget-specific config
}

// Clone returns a deep copy, so one copy can be changed (for example icon
// paths filled in) while pages are still rendering from the other.
func (c Config) Clone() Config {
	out := c
	out.Services = make([]Section, len(c.Services))
	for i, section := range c.Services {
		section.Items = append([]Item(nil), section.Items...)
		out.Services[i] = section
	}
	out.Widgets = make([]Widget, len(c.Widgets))
	for i, widget := range c.Widgets {
		if widget.Config != nil {
			cfg := make(map[string]string, len(widget.Config))
			for k, v := range widget.Config {
				cfg[k] = v
			}
			widget.Config = cfg
		}
		out.Widgets[i] = widget
	}
	return out
}

var (
	// AppConfig is the live config. Read it under ConfigMu.RLock; replace it
	// only through LoadConfig, SaveConfig or UpdateConfig.
	AppConfig  Config
	ConfigPath string
	ConfigMu   sync.RWMutex

	// lastWritten is the file content this process last wrote, so the
	// file watcher can tell our own saves from edits made elsewhere.
	lastWritten   []byte
	lastWrittenMu sync.Mutex

	// PredefinedFonts are fonts every browser has; anything else is treated
	// as a Google Font and downloaded.
	PredefinedFonts = map[string]bool{
		"system":          true,
		"Arial":           true,
		"Helvetica":       true,
		"Georgia":         true,
		"Times New Roman": true,
		"Courier New":     true,
		"Verdana":         true,
		"Trebuchet MS":    true,
		"Impact":          true,
	}
)

// ParseConfig parses YAML config data into a Config struct
func ParseConfig(data []byte) (Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Theme.SecondaryColor == "" {
		cfg.Theme.SecondaryColor = cfg.Theme.PrimaryColor
	}
	return cfg, nil
}

// LoadConfig reads the config file and makes it the live config.
func LoadConfig() error {
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return err
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return err
	}
	_, err = applyConfig(cfg, false)
	return err
}

// SaveConfig writes the live config to the config file.
func SaveConfig() error {
	ConfigMu.RLock()
	cfg := AppConfig.Clone()
	ConfigMu.RUnlock()
	_, err := applyConfig(cfg, true)
	return err
}

// UpdateConfig replaces the live config and writes it to the config file.
// The warning, if any, is for the user: the config was saved, but its font
// could not be downloaded.
func UpdateConfig(cfg Config) (warning string, err error) {
	return applyConfig(cfg, true)
}

// applyConfig downloads what cfg refers to (a Google Font, icon_name
// icons), makes it the live config, and writes it to disk if asked to or
// if downloading filled in icon paths. Downloads happen before ConfigMu is
// taken, so page renders never wait on the network. A failed font download
// is returned as a warning and doesn't stop the config from being applied.
func applyConfig(cfg Config, write bool) (warning string, err error) {
	if cfg.Theme.FontFamily != "" {
		if err := DownloadGoogleFont(cfg.Theme.FontFamily); err != nil {
			warning = fmt.Sprintf("couldn't download the font %q: %v", cfg.Theme.FontFamily, err)
			log.Printf("Warning: %s", warning)
		}
	}
	if ProcessIconNames(&cfg) {
		write = true
	}

	ConfigMu.Lock()
	AppConfig = cfg
	ConfigMu.Unlock()

	if !write {
		return warning, nil
	}
	return warning, writeConfigFile(cfg)
}

func writeConfigFile(cfg Config) error {
	data, err := yaml.Marshal(&cfg)
	if err != nil {
		return err
	}
	if err := EnsureDir(filepath.Dir(ConfigPath)); err != nil {
		return err
	}

	lastWrittenMu.Lock()
	defer lastWrittenMu.Unlock()
	// Written in place, not via rename: Docker users often bind-mount the
	// config as a single file, which a rename would break.
	if err := os.WriteFile(ConfigPath, data, 0644); err != nil {
		return err
	}
	lastWritten = data
	return nil
}

// WatchConfigFile reloads the config whenever the file changes on disk.
// It watches the file's directory, not the file itself, so editors that
// save by replacing the file are noticed too. Changes are acted on once
// writes settle, and content this process wrote itself is ignored.
func WatchConfigFile() {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("Failed to create file watcher: %v", err)
		return
	}
	defer watcher.Close()

	if err := watcher.Add(filepath.Dir(ConfigPath)); err != nil {
		log.Printf("Failed to watch config directory: %v", err)
		return
	}
	log.Printf("👀 Watching %s for changes", ConfigPath)

	configFile := filepath.Clean(ConfigPath)
	const settle = 200 * time.Millisecond
	reload := time.AfterFunc(time.Hour, reloadIfChanged)
	reload.Stop()

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			if filepath.Clean(event.Name) == configFile && event.Has(fsnotify.Write|fsnotify.Create) {
				reload.Reset(settle)
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			log.Printf("File watcher error: %v", err)
		}
	}
}

func reloadIfChanged() {
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		log.Printf("❌ Failed to read config: %v", err)
		return
	}

	lastWrittenMu.Lock()
	ours := bytes.Equal(data, lastWritten)
	lastWrittenMu.Unlock()
	if ours {
		return
	}

	log.Printf("📝 Config file changed, reloading...")
	cfg, err := ParseConfig(data)
	if err != nil {
		log.Printf("❌ Failed to reload config: %v", err)
		return
	}
	if _, err := applyConfig(cfg, false); err != nil {
		log.Printf("❌ Failed to apply config: %v", err)
		return
	}
	log.Printf("✓ Config reloaded from %s", ConfigPath)
}

func GetDefaultConfig() Config {
	return Config{
		Title:    "Statis",
		Subtitle: "Welcome home",
		Theme: Theme{
			PrimaryColor:    "#33C3F0",
			SecondaryColor:  "#33C3F0",
			BackgroundColor: "#1a1a2e",
			CardColor:       "#16213e",
			TextColor:       "#eaeaea",
			FontFamily:      "system",
		},
		Layout: Layout{
			WidgetColumns:  4,
			ServiceColumns: 8,
			CardsPerRow:    3,
		},
		Services: []Section{
			{
				Name: "Infrastructure",
				Items: []Item{
					{Name: "Proxmox", URL: "https://proxmox.local:8006", IconText: "🖥️", Description: "Hypervisor"},
					{Name: "TrueNAS", URL: "https://truenas.local", IconText: "💾", Description: "Storage"},
					{Name: "Portainer", URL: "https://portainer.local:9443", IconText: "🐳", Description: "Containers"},
				},
			},
			{
				Name: "Media",
				Items: []Item{
					{Name: "Plex", URL: "https://plex.local:32400", IconText: "🎬", Description: "Media Server"},
					{Name: "Jellyfin", URL: "https://jellyfin.local:8096", IconText: "📺", Description: "Media Server"},
					{Name: "Sonarr", URL: "https://sonarr.local:8989", IconText: "📡", Description: "TV Shows"},
				},
			},
			{
				Name: "Monitoring",
				Items: []Item{
					{Name: "Uptime Kuma", URL: "https://uptime.local:3001", IconText: "📊", Description: "Status Page"},
					{Name: "Grafana", URL: "https://grafana.local:3000", IconText: "📈", Description: "Dashboards"},
					{Name: "Prometheus", URL: "https://prometheus.local:9090", IconText: "🔥", Description: "Metrics"},
				},
			},
		},
		Widgets: []Widget{
			{
				Type:  "uptime-kuma",
				Title: "Service Status",
				Config: map[string]string{
					"url":  "https://uptime.local:3001",
					"slug": "servers",
				},
			},
			{
				Type:  "uptime-kuma",
				Title: "Service Status",
				Config: map[string]string{
					"url":  "https://uptime.local:3001",
					"slug": "services",
				},
			},
		},
	}
}
