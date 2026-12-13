package httpapi

import (
	"io/fs"
	"net/http"
	"os"
	"strings"
)

func servePublicFiles(root *os.Root) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if !isPublicPath(name) {
			http.NotFound(w, r)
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

		http.ServeContent(w, r, name, info.ModTime(), file)
	}
}

func isPublicPath(name string) bool {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") {
		return false
	}
	for component := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(component, ".") {
			return false
		}
	}
	return true
}
