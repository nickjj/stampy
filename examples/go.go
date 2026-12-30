package main

import (
	"encoding/json/v2"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
)

func newAssetURL(publicDir string) func(string) string {
	baseURL := strings.TrimRight(os.Getenv("APP_ASSET_URL"), "/")
	manifest := map[string]string{}

	root, err := os.OpenRoot(publicDir)
	if err != nil {
		panic(err)
	}

	// Allow the manifest to not exist which is common in development.
	data, err := root.ReadFile(".manifest.json")
	if closeErr := root.Close(); closeErr != nil {
		panic(closeErr)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		panic(err)
	}

	if len(data) > 0 {
		if err := json.Unmarshal(data, &manifest); err != nil {
			panic(err)
		}
	}

	return func(filename string) string {
		filename = strings.TrimLeft(filename, "/")

		digested, ok := manifest[filename]
		if !ok {
			digested = filename
		}

		url := "/" + digested
		if baseURL != "" {
			url = baseURL + url
		}

		return url
	}
}

func main() {
	publicDir := "public"

	tmpl := template.Must(template.New("index.html").Funcs(template.FuncMap{
		"assetURL": newAssetURL(publicDir),
	}).Parse(`<link rel="stylesheet" href="{{ assetURL "css/app.css" }}">` + "\n"))

	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if err := tmpl.Execute(w, nil); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})

	mux.Handle("GET /", http.FileServer(http.Dir(publicDir)))

	addr := "0.0.0.0:8000"
	log.Printf("Listening on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
