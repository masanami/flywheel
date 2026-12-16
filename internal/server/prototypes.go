package server

import (
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// prototypesPrefix は試作を配る口の URL の前置き。`/prototypes/<ワークスペース>/<試作の名前>/<パス>`。
// 正本は docs/features/prototype-links.md。
const prototypesPrefix = "/prototypes/"

// prototypeContentTypes は拡張子ごとの種類（OS の設定に左右されないよう、コードに持つ）。表に無いものは text/plain。
var prototypeContentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".htm":  "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

func prototypeContentType(name string) string {
	if ct, ok := prototypeContentTypes[strings.ToLower(path.Ext(name))]; ok {
		return ct
	}
	return "text/plain; charset=utf-8"
}

// prototypeCSP は試作を配る口のすべての応答に付ける Content-Security-Policy。origin は検査を通った Host から作る
// `http://<Host>`。sandbox に allow-same-origin を付けない（試作は flywheel の画面と別の、どこにも属さない配信元になる）。
func prototypeCSP(origin string) string {
	src := origin + "/prototypes/"
	return strings.Join([]string{
		"sandbox allow-scripts allow-forms allow-modals",
		"default-src 'none'",
		"script-src 'unsafe-inline' " + src,
		"style-src 'unsafe-inline' " + src,
		"img-src data: blob: " + src,
		"media-src data: blob: " + src,
		"font-src data:",
		"connect-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}

// prototypeHandler は GET・HEAD …/prototypes/<ワークスペース>/<試作の名前>/<パス>。ストアもファイルも変えない。
// 置き場の解決とファイルを開く処理は core（Store.OpenPrototype）が持ち、ここは URL の解釈と応答のヘッダだけを受け持つ。
// ServeMux のパスの整え（`..` や `//` の転送）より前に newHandler が呼ぶので、r.URL.Path は要求のままの（復号した）値。
func prototypeHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", prototypeCSP("http://"+r.Host))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, CodeUsageError, "method not allowed")
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, prototypesPrefix)
		trailingSlash := strings.HasSuffix(rest, "/")
		parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
		if len(parts) < 2 {
			writePrototypeNotFound(w) // 試作の名前が無い（置き場の全体の一覧は出さない）
			return
		}
		var node *core.PrototypeNode
		err := readForCards(r.Context(), fleet, parts[0], func(st *core.Store) (err error) {
			node, err = st.OpenPrototype(parts[1:])
			return err
		})
		switch {
		case errors.Is(err, core.ErrPrototypeNotFound):
			writePrototypeNotFound(w)
			return
		case err != nil:
			var le *LookupError
			if errors.As(err, &le) && le.Status == http.StatusNotFound {
				writePrototypeNotFound(w) // 無いワークスペースも、試作が見つかりません、のページ
				return
			}
			writeLookupOrCoreError(w, err)
			return
		}
		defer node.Close()
		switch {
		case !node.Dir:
			serveRegular(w, r, node.File, parts[len(parts)-1])
		case !trailingSlash:
			// 相対の参照が正しく解決されるよう、末尾に / を付けた URL へ転送する。
			target := r.URL.EscapedPath() + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		case node.Index != nil:
			serveRegular(w, r, node.Index, "index.html")
		default:
			writePrototypeListing(w, r, parts[1:], node.Entries)
		}
	}
}

// serveRegular は開いたファイルを、全部をメモリへ読まずに返す（HEAD は本文なし）。更新日時は渡さない（毎回その時点の中身を返す）。
func serveRegular(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, name string) {
	w.Header().Set("Content-Type", prototypeContentType(name))
	http.ServeContent(w, r, name, time.Time{}, f)
}

func writePrototypeNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("<!doctype html><html lang=\"ja\"><meta charset=\"utf-8\"><title>試作が見つかりません</title><h1>試作が見つかりません</h1>\n"))
}

// writePrototypeListing は直下のファイルとディレクトリの名前をリンクで並べたページを書く。名前は HTML として
// 解釈されない形（エスケープ）で出し、リンクの行き先は URL として符号化する。
func writePrototypeListing(w http.ResponseWriter, r *http.Request, elems []string, entries []core.PrototypeEntry) {
	var b strings.Builder
	title := html.EscapeString(strings.Join(elems, "/") + "/")
	b.WriteString("<!doctype html><html lang=\"ja\"><meta charset=\"utf-8\"><title>" + title + "</title>\n<h1>" + title + "</h1>\n<ul>\n")
	for _, e := range entries {
		href := "./" + strings.ReplaceAll(url.PathEscape(e.Name), ":", "%3A")
		label := e.Name
		if e.Dir {
			href += "/"
			label += "/"
		}
		b.WriteString("<li><a href=\"" + html.EscapeString(href) + "\">" + html.EscapeString(label) + "</a></li>\n")
	}
	b.WriteString("</ul>\n")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(b.String()))
	}
}
