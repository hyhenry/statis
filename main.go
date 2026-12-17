package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"

	"statis/internal"
)

//go:embed static templates
var embeddedFS embed.FS

func main() {
	internal.ConfigPath = envOr("CONFIG_PATH", "./config.yaml")
	port := envOr("PORT", "8080")

	if err := internal.LoadConfig(); err != nil {
		log.Printf("Warning: Could not load config from %s: %v", internal.ConfigPath, err)
		log.Println("Using default configuration")
		internal.AppConfig = internal.GetDefaultConfig()
		if err := internal.SaveConfig(); err != nil {
			log.Printf("Warning: Could not save default config: %v", err)
		}
	}

	staticFS, _ := fs.Sub(embeddedFS, "static")
	templatesFS, _ := fs.Sub(embeddedFS, "templates")
	if err := internal.BuildBundles(staticFS); err != nil {
		log.Fatalf("Failed to build page assets: %v", err)
	}
	templates, err := internal.LoadTemplates(templatesFS)
	if err != nil {
		log.Fatalf("Failed to parse templates: %v", err)
	}
	internal.Templates = templates

	go internal.WatchConfigFile()

	mux := http.NewServeMux()

	// Pages and their bundled CSS/JS
	mux.HandleFunc("/", internal.HandleIndex)
	mux.HandleFunc("/settings", internal.HandleSettings)
	mux.HandleFunc("/assets/", internal.HandleAsset)

	// Downloaded fonts and icons, plus the raw embedded static files
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	mux.Handle("/fonts/", http.StripPrefix("/fonts/", http.FileServer(http.Dir(internal.FontsDir))))
	mux.Handle("/icons/", http.StripPrefix("/icons/", http.FileServer(http.Dir(internal.IconsDir))))

	// Config and assets API
	mux.HandleFunc("/api/config", internal.HandleAPIConfig)
	mux.HandleFunc("/api/assets/clean-unused", internal.HandleCleanUnusedAssets)
	mux.HandleFunc("/api/icons/search", internal.HandleIconSearch)
	mux.HandleFunc("/api/icons/download", internal.HandleIconDownload)
	mux.HandleFunc("/api/icons/upload", internal.HandleIconUpload)

	// Widget data. Proxies to other servers share recent answers between
	// open dashboards; system stats are local and always live.
	const shared = 15 * time.Second
	mux.HandleFunc("/api/widget/system-stats", internal.HandleSystemStats)
	mux.HandleFunc("/api/widget/uptime-kuma", internal.CacheResponses(shared, internal.HandleUptimeKumaProxy))
	mux.HandleFunc("/api/widget/truenas-scale", internal.CacheResponses(shared, internal.HandleTrueNASSCALEWidget))
	mux.HandleFunc("/api/widget/unraid", internal.CacheResponses(shared, internal.HandleUnraidWidget))
	mux.HandleFunc("/api/widget/rss", internal.CacheResponses(2*time.Minute, internal.HandleRSSWidget))

	log.Printf("🏠 Statis starting on http://localhost:%s", port)
	log.Printf("📁 Config file: %s", internal.ConfigPath)
	log.Fatal(http.ListenAndServe(":"+port, internal.Compress(mux)))
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
