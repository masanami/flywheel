package harness

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// codexServers は、利用者の config.toml にある MCP サーバの名前を読む。
// 読み落としたサーバは動いてしまうので、分からない書き方が 1 つでもあれば complete を偽にする。
func codexServers(env []string, dir string) (names []string, complete bool) {
	home := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && v != "" {
			home = v
			break
		} else if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = filepath.Join(v, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(dir, home) // Codex は作業場所から読む
	}
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	return mcpServers(string(b))
}

// mcpServers は TOML の全体を文法どおりにたどり、mcp_servers の直下の名前を集める。
// 別の場所の mcp_servers（プロファイルなど）は、効くかどうかを決められないので、分からないものとして扱う。
func mcpServers(text string) (names []string, complete bool) {
	if !utf8.ValidString(text) {
		return nil, false
	}
	complete = true
	t := toml{s: strings.TrimPrefix(text, "\ufeff")}
	t.key = func(path []string, table bool) {
		switch {
		case path[0] != "mcp_servers":
			complete = complete && !slices.Contains(path, "mcp_servers")
		case len(path) == 1 || len(path) == 2:
			complete = complete && table
		}
		if path[0] == "mcp_servers" && len(path) > 1 && !slices.Contains(names, path[1]) {
			names = append(names, path[1])
		}
	}
	return names, t.document() && complete
}

// toml は TOML の構造だけをたどる。値の意味は調べず、キーを見つけるたびに key を呼ぶ。
// table は、キーの指すものが表か。どの関数も、文法から外れた書き方なら偽を返す。
type toml struct {
	s   string // 残り
	key func(path []string, table bool)
}

func (t *toml) eat(token string) bool {
	rest, ok := strings.CutPrefix(t.s, token)
	t.s = rest
	return ok
}

func (t *toml) newline() bool { return t.eat("\n") || t.eat("\r\n") }

func (t *toml) space() { t.s = strings.TrimLeft(t.s, " \t") }

// gap は、空白と注釈と改行を読み飛ばす。
func (t *toml) gap() bool {
	for {
		t.space()
		if strings.HasPrefix(t.s, "#") && !t.comment() {
			return false
		}
		if !t.newline() {
			return true
		}
	}
}

func (t *toml) comment() bool {
	end := strings.IndexByte(t.s, '\n')
	if end < 0 {
		end = len(t.s)
	}
	line := t.s[:end]
	t.s = t.s[end:]
	return !strings.Contains(strings.TrimSuffix(line, "\r"), "\r")
}

func (t *toml) document() bool {
	var in []string
	for {
		if !t.gap() {
			return false
		}
		if t.s == "" {
			return true
		}
		var ok bool
		if t.eat("[[") {
			if in, ok = t.path(nil); !ok || !t.eat("]]") {
				return false
			}
			t.key(in, len(in) > 2)
		} else if t.eat("[") {
			if in, ok = t.path(nil); !ok || !t.eat("]") {
				return false
			}
			t.key(in, true)
		} else if !t.pair(in) {
			return false
		}
		t.space()
		if strings.HasPrefix(t.s, "#") && !t.comment() || t.s != "" && !t.newline() {
			return false
		}
	}
}

func (t *toml) pair(in []string) bool {
	path, ok := t.path(in)
	return ok && t.eat("=") && t.value(path)
}

var tomlBare = regexp.MustCompile(`^[A-Za-z0-9_-]+`)

// path は点でつないだキーを読み、in の下のパスにする。
func (t *toml) path(in []string) ([]string, bool) {
	path := slices.Clone(in)
	for {
		t.space()
		name, ok := tomlBare.FindString(t.s), true
		switch {
		case name != "":
			t.s = t.s[len(name):]
		case strings.HasPrefix(t.s, `"`), strings.HasPrefix(t.s, "'"):
			name, ok = t.line()
		default:
			ok = false
		}
		if !ok {
			return nil, false
		}
		path = append(path, name)
		if t.space(); !t.eat(".") {
			return path, true
		}
	}
}

// value は path の値を読む。
func (t *toml) value(path []string) bool {
	t.space()
	inline := t.eat("{")
	t.key(path, inline)
	switch {
	case inline:
		return t.list("}", func() bool { return t.pair(path) })
	case t.eat("["):
		// 配列の中の表は path の直下の表ではないので、名前には数えない。
		return t.list("]", func() bool { return t.value(append(slices.Clone(path), "")) })
	case strings.HasPrefix(t.s, `"""`), strings.HasPrefix(t.s, "'''"):
		return t.block()
	case strings.HasPrefix(t.s, `"`), strings.HasPrefix(t.s, "'"):
		_, ok := t.line()
		return ok
	}
	end := strings.IndexAny(t.s, ",]}#\r\n")
	if end < 0 {
		end = len(t.s)
	}
	word := strings.TrimRight(t.s[:end], " \t")
	t.s = t.s[end:]
	return tomlWord.MatchString(word)
}

var tomlWord = regexp.MustCompile(`^[A-Za-z0-9+_.:-]+( [0-9][0-9:.Z+-]*)?$`) // 数・真偽・日時

func (t *toml) list(end string, item func() bool) bool {
	for {
		if !t.gap() {
			return false
		}
		if t.eat(end) {
			return true
		}
		if !item() || !t.gap() {
			return false
		}
		if !t.eat(",") {
			return t.eat(end)
		}
	}
}

// block は複数行の文字列を読み飛ばす。中身は、表の開始のように見えても値の一部。
func (t *toml) block() bool {
	quote := t.s[:1]
	for t.s = t.s[3:]; t.s != ""; {
		switch {
		case t.eat(quote + quote + quote):
			_ = t.eat(quote) && t.eat(quote) // 閉じる直前の引用符は、2 つまで中身
			return true
		case quote == `"` && t.s[0] == '\\' && len(t.s) > 1:
			t.s = t.s[2:]
		default:
			t.s = t.s[1:]
		}
	}
	return false
}

var tomlEscapes = map[byte]string{'b': "\b", 't': "\t", 'n': "\n", 'f': "\f", 'r': "\r", 'e': "\x1b", '"': `"`, '\\': `\`}

// line は 1 行の文字列を読む。
func (t *toml) line() (string, bool) {
	quote := t.s[0]
	var b strings.Builder
	for i := 1; i < len(t.s); i++ {
		switch c := t.s[i]; {
		case c == quote:
			t.s = t.s[i+1:]
			return b.String(), true
		case c == '\n' || c == '\r':
			return "", false
		case c != '\\' || quote == '\'':
			b.WriteByte(c)
		default:
			if i++; i == len(t.s) {
				return "", false
			}
			if v, ok := tomlEscapes[t.s[i]]; ok {
				b.WriteString(v)
				continue
			}
			n := map[byte]int{'x': 2, 'u': 4, 'U': 8}[t.s[i]]
			if n == 0 || i+n >= len(t.s) {
				return "", false
			}
			v, err := strconv.ParseUint(t.s[i+1:i+1+n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return "", false
			}
			b.WriteRune(rune(v))
			i += n
		}
	}
	return "", false
}
