package flow

// flow list の派生元の欄（派生元の状態・複製の後に変わったか・派生元との差）。画面と API が定義の YAML を読まずに済むよう、
// 定義の中身を比べる処理はこのファイルだけに置く。
//
// 派生元との差は、複製した時点の元の控え（フォルダーの origin/）と、いまの定義を比べる。いまの派生元とは比べない
// （flywheel を上げて派生元が変わっても、複製の後に手を入れていない定義は「差なし」のまま）。origin/ が読めないときだけ、
// いまの派生元と比べる。差は、ステップの内容（定義の YAML のステップ 1 つの中身と、ステップが指す指示文の中身）で見る。
// サブエージェントの控え（agents/）は実行に使わないので比べない。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 派生元の状態（flow list の derived_state）。
const (
	derivedFound      = "found"
	derivedUnreadable = "unreadable"
	derivedNotFound   = "not_found"
)

// 派生元との差の種類（flow list の diff.state）。
const (
	diffSame       = "same"
	diffChanged    = "changed"
	diffUnreadable = "unreadable"
)

// listDiff は派生元との差。State が changed のときだけ、Removed・Added・Changed（ステップの id。定義の宣言の順）を持つ。
type listDiff struct {
	// State は same（差なし）・changed（外した・足した・変えたがある）・unreadable（派生元を読めない）。
	State   string   `json:"state"`
	Removed []string `json:"removed"`
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
}

// listedFlow は flow list の 1 件の材料。
type listedFlow struct {
	entry listEntry
	d     *definition
	wf    *workflow.Workflow // 元の定義の構文（読めなければ nil）
}

// describeDerived は it の派生元の欄（derived_state・derived_changed・diff）を入れる。派生元の記録が無ければ何もしない。
func (r *flowReader) describeDerived(it *listedFlow, byName map[string]*listedFlow) {
	from := it.d.DerivedFrom
	if from == nil {
		return
	}
	src := byName[from.Name]
	if src == nil {
		src = byName[currentBuiltinName(from.Name)] // 名前を変える前に複製した定義は、いまの名前のシステムと比べる
	}
	state := derivedFound
	switch {
	case src == nil:
		state = derivedNotFound
	case src.wf == nil:
		state = derivedUnreadable
	}
	it.entry.DerivedState = &state
	if src != nil && from.ContentSHA256 != "" && src.entry.ContentSHA256 != "" {
		changed := src.entry.ContentSHA256 != from.ContentSHA256
		it.entry.DerivedChanged = &changed
	}
	if state != derivedFound {
		it.entry.Diff = &listDiff{State: diffUnreadable, Removed: []string{}, Added: []string{}, Changed: []string{}}
		return
	}
	if it.wf == nil {
		return // この定義自身の構文を読めないので、比べられない
	}
	it.entry.Diff = r.diff(it, src)
}

// stepSnapshot は定義のステップごとの内容の印（宣言の順）。
type stepSnapshot struct {
	order []string
	sigs  map[string]string
}

// diff は、複製した時点の控え（無ければいまの派生元）に対する、it の定義の差を返す。
func (r *flowReader) diff(it, src *listedFlow) *listDiff {
	cur := snapshotOf(it.wf, func(ref string) []byte { return r.promptData(it.d, ref) })
	ref, ok := r.originSnapshot(it.d)
	if !ok {
		ref = snapshotOf(src.wf, func(ref string) []byte { return r.promptData(src.d, ref) })
	}
	out := &listDiff{State: diffSame, Removed: []string{}, Added: []string{}, Changed: []string{}}
	for _, id := range ref.order {
		if _, kept := cur.sigs[id]; !kept {
			out.Removed = append(out.Removed, id)
		}
	}
	for _, id := range cur.order {
		before, existed := ref.sigs[id]
		switch {
		case !existed:
			out.Added = append(out.Added, id)
		case before != cur.sigs[id]:
			out.Changed = append(out.Changed, id)
		}
	}
	if len(out.Removed)+len(out.Added)+len(out.Changed) > 0 {
		out.State = diffChanged
	}
	return out
}

// snapshotOf は定義 wf のステップごとの内容の印を作る。prompt は指示文の参照（定義のディレクトリからの相対）から中身を返す
// （読めなければ nil）。
func snapshotOf(wf *workflow.Workflow, prompt func(ref string) []byte) stepSnapshot {
	snap := stepSnapshot{sigs: map[string]string{}}
	for _, s := range wf.Steps {
		var b strings.Builder
		canonical(&b, reflect.ValueOf(s))
		if s.Prompt != "" {
			sum := sha256.Sum256(prompt(s.Prompt))
			b.WriteString("|prompt=" + hex.EncodeToString(sum[:]))
		}
		snap.order = append(snap.order, s.ID)
		snap.sigs[s.ID] = b.String()
	}
	return snap
}

// canonicalSkip は、ステップの内容の印に入れない欄（定義の中の行番号と、読み込み時に解決した出力の型）。
var canonicalSkip = map[string]bool{"Line": true, "AllowPRMergeLine": true, "OutputSchema": true}

// canonical は v を、欄の名前と値だけで決まる文字列にして b へ書く（行番号は入れない）。
func canonical(b *strings.Builder, v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		canonical(b, v.Elem())
	case reflect.Struct:
		b.WriteByte('{')
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() || canonicalSkip[f.Name] {
				continue
			}
			b.WriteString(f.Name + "=")
			canonical(b, v.Field(i))
			b.WriteByte(';')
		}
		b.WriteByte('}')
	case reflect.Slice, reflect.Array:
		b.WriteByte('[')
		for i := 0; i < v.Len(); i++ {
			canonical(b, v.Index(i))
			b.WriteByte(',')
		}
		b.WriteByte(']')
	case reflect.String:
		fmt.Fprintf(b, "%q", v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprintf(b, "%d", v.Int())
	case reflect.Float32, reflect.Float64:
		fmt.Fprintf(b, "%v", v.Float())
	case reflect.Bool:
		fmt.Fprintf(b, "%t", v.Bool())
	default:
		fmt.Fprintf(b, "%v", v)
	}
}

// promptData は d の定義のステップが指す指示文の中身を、実行の写しを作るときと同じ順（locatePrompt）で探して返す。
// 見つからなければ nil。flow show と違い、組み込みの指示文を書き出さない。
func (r *flowReader) promptData(d *definition, ref string) []byte {
	base := FlowsDir(r.env.Workspace)
	if d.Layout == layoutFolder {
		base = filepath.Dir(d.Path)
	}
	return locatePrompt(d.Layout, base, r.builtinDir, ref).data
}

// originSnapshot はフォルダーの形の定義の origin/（複製した時点の元の定義と指示文）から、ステップの内容の印を作る。
// origin/ が無い・読めない・定義を読めないときは false。
func (r *flowReader) originSnapshot(d *definition) (stepSnapshot, bool) {
	if d.Layout != layoutFolder {
		return stepSnapshot{}, false
	}
	dir := filepath.Dir(d.Path)
	yamlRel := filepath.Join(originDir, folderDefinitionFile)
	data, found, problem := readWorkspaceFile(dir, yamlRel)
	if problem != nil || !found {
		return stepSnapshot{}, false
	}
	wf, err := workflow.Parse(filepath.Join(dir, yamlRel), data)
	if err != nil {
		return stepSnapshot{}, false
	}
	// 指示文が 1 つでも origin/ に無ければ、控えを読めないものとして、いまの派生元と比べる（空の指示文と取り違えない）。
	missing := false
	snap := snapshotOf(wf, func(ref string) []byte {
		rel := filepath.Clean(ref)
		if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			missing = true
			return nil
		}
		b, found, problem := readWorkspaceFile(dir, filepath.Join(originDir, rel))
		if problem != nil || !found {
			missing = true
			return nil
		}
		return b
	})
	return snap, !missing
}
