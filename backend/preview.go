package main

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
)

func previewHandler(root *os.Root, api http.Handler, analyticsEnabled, moderatorPreview bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		redirect := ""
		switch r.URL.Path {
		case "/":
			name = "index.html"
		case "/landing", "/landing/":
			name = "landing/index.html"
			if r.URL.Path == "/landing" {
				redirect = "/landing/"
			}
		case "/moderators":
			redirect = "/moderators/"
		}
		if moderatorPreview && (r.URL.Path == "/moderators" || strings.HasPrefix(r.URL.Path, "/moderators/")) {
			asset := strings.TrimPrefix(r.URL.Path, "/moderators/")
			if asset == "" || r.URL.Path == "/moderators" {
				asset = "index.html"
			}
			if !moderatorAsset(asset) {
				http.NotFound(w, r)
				return
			}
			name = "moderators/public/" + asset
		} else if !previewAsset(name) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		if redirect != "" {
			target := url.URL{Path: redirect, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, target.String(), http.StatusPermanentRedirect)
			return
		}
		file, err := root.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if name == "index.html" || (analyticsEnabled && name == "landing/index.html") {
			page, err := io.ReadAll(file)
			if err != nil {
				http.Error(w, "Could not read site", http.StatusInternalServerError)
				return
			}
			site := "landing"
			if name == "index.html" {
				site = "app"
				page = bytes.Replace(page, []byte(`<meta name="jospat-workspace-api" content="off">`),
					[]byte(`<meta name="jospat-workspace-api" content="on">`), 1)
			}
			if analyticsEnabled {
				page = bytes.Replace(page, []byte(`<head>`), []byte(`<head><script defer src="/visitor-analytics.js" data-site="`+site+`"></script>`), 1)
			}
			http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(page))
			return
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	})
}

func moderatorAsset(name string) bool {
	switch name {
	case "index.html", "styles.css", "app.js", "analytics-data.js", "inbox.js", "assets/orbit.webp":
		return true
	}
	return false
}

func previewAsset(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, `:\`) {
		return false
	}
	switch name {
	case "index.html", "landing/index.html", "style.css", "theme.css", "workspace.css", "support.css", "app.js",
		"calendar-api.css", "workspace-api.js", "visitor-analytics.js",
		"hub.js", "journal.js", "mind.js", "goals.js", "today.js", "habits.js", "planner.js", "space.js",
		"backup.js", "planet.js", "interactions.js", "note-files.js", "notes.js", "focus-audio.js",
		"focus.js", "progress-jar.js", "avoidance.js", "support.js", "vendor/note-editor.js":
		return true
	}
	dir, file := path.Split(name)
	if strings.HasPrefix(file, ".") {
		return false
	}
	return dir == "audio/" && path.Ext(file) == ".mp3" ||
		(dir == "audio/art/" || dir == "audio/scenes/" || dir == "landing/silk-31/") && path.Ext(file) == ".webp"
}
