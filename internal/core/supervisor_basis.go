package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// このファイルは、子の問いへの答えの根拠（basis の path）の検査を持つ（区切り S4b-3）。LLM を使わず、場所だけを確かめる。
// 根拠として数えるのは、リンクを解決した後の場所が、ワークスペースの根の下の通常のファイルであるもの。
// 数えないもの: ワークスペースの外・リンクの先が外・ディレクトリ・ストアの置き場（.flywheel/）の下・存在しない場所。
// 中身が合っているかは確かめない。
// 例外として、対象のリポジトリの元のクローン（置き場の下でも。.git の下を除く）と、印のある待ちの実行の記録の場所の下は数える（countableBasisIn）。
//
// 下書きの問いの答えの根拠は、規則が違う（specBasisCounts。対象でないリポジトリの元のクローンとタスクの作業場所を、置き場の外でも数えない）。

// isStoreDirName は、パスの最初の要素 first がストアの置き場の名前かを返す。macOS の既定のファイルシステムは大文字と小文字を区別しないので、区別せずに比べる。
func isStoreDirName(first string) bool { return strings.EqualFold(first, flywheelDirName) }

// basisCounts は根拠の場所 path が、根拠として数えられるかを返す。root はワークスペースの根。
func basisCounts(root, path string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(root) == "" {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	if realRoot, err = filepath.Abs(realRoot); err != nil {
		return false
	}
	target := path
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	if isUnderStoreDir(root, target) {
		return false // 書かれた場所がストアの置き場の下（リンクの先に関わらず）
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false // 存在しない・解決できない
	}
	rel, err := filepath.Rel(realRoot, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false // 根の外
	}
	if first := strings.Split(rel, string(filepath.Separator))[0]; isStoreDirName(first) {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular()
}

// childBasisPlaces は、子の問いの答えの根拠に、basisCounts の規則に加えて数える場所。どれも flywheel が決める（委譲先が書いた場所は使わない）。
type childBasisPlaces struct {
	// RunRecordDir は、その待ちの実行の記録の場所（runRecordLocation の値。契約の待ちで run_record_basis が真のときだけ渡す。空なら無し）。
	RunRecordDir string
	// TargetBase は、問いを出した実行の対象のリポジトリの元のクローン（宣言の slots.base。空なら無し）。
	TargetBase string
}

// countableBasisIn は basis のうち、根拠として数えられるものの件数を返す。places の場所の下の通常のファイルも数える。
func countableBasisIn(root string, places childBasisPlaces, basis []SupervisorBasis) int {
	n := 0
	for _, b := range basis {
		if basisCounts(root, b.Path) || (places.RunRecordDir != "" && runRecordBasisCounts(root, places.RunRecordDir, b.Path)) ||
			targetBaseBasisCounts(root, places.TargetBase, b.Path) {
			n++
		}
	}
	return n
}

// targetBaseBasisCounts は、根拠の場所 path が、対象のリポジトリの元のクローン base（宣言の slots.base。空なら数えない）の下の通常のファイルとして
// 数えられるかを返す。リンクを解決した後の場所で見て、ワークスペースの外と、元のクローンの .git の下は数えない。
func targetBaseBasisCounts(root, base, path string) bool {
	if base == "" {
		return false
	}
	resolved, ok := resolveWorkspaceFile(root, path)
	if !ok {
		return false
	}
	counts, _ := countsUnderTargetBase(root, base, resolved)
	return counts
}

// countsUnderTargetBase は、リンクを解決した絶対パス resolved が元のクローン base の下か（under）と、根拠として数えるか（counts。.git の下は数えない）を返す。
func countsUnderTargetBase(root, base, resolved string) (counts, under bool) {
	parts, ok := partsBelow(resolved, inWorkspace(root, base))
	if !ok {
		return false, false
	}
	return !slices.ContainsFunc(parts, func(p string) bool { return strings.EqualFold(p, ".git") }), true
}

// targetBaseOfWorkDir は、契約の実行を始めた作業ディレクトリ workDir（flywheel が start のときに記録した値）が、宣言 conn のリポジトリの元のクローン
// （slots.base）なら、その base（宣言の値のまま）を返す。作業用クローンの形（base が無い）・記録の無い実行・宣言に無い場所では空。
func targetBaseOfWorkDir(root string, conn *ConnectorsDeclaration, workDir string) string {
	if conn == nil || workDir == "" {
		return ""
	}
	for _, r := range conn.Repos {
		if r.Slots.Base != "" && filepath.Clean(inWorkspace(root, r.Slots.Base)) == filepath.Clean(workDir) {
			return r.Slots.Base
		}
	}
	return ""
}

// inWorkspace は、p が絶対パスならそのまま、相対ならワークスペースの根 root からのパスにする。
// 絶対パスの `..` は、ここでは畳まない（リンクを解決する前に畳むと、リンクの先から戻る書き方や、存在しない要素を挟む書き方が、中のファイルに見える）。
func inWorkspace(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

// resolveWorkspaceFile は、根拠の場所 path のリンクを解決した絶対パスを返す。ワークスペースの根 root の下の通常のファイルでなければ ok=false。
func resolveWorkspaceFile(root, path string) (resolved string, ok bool) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(root) == "" {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(inWorkspace(root, path))
	if err != nil {
		return "", false
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return "", false
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	_, ok = partsBelow(resolved, root)
	return resolved, ok
}

// runRecordsDirParts は、フローの実行の記録の置き場（ワークスペースの根からの相対）の要素。internal/flow は import しないので、ここで名前を持つ。
var runRecordsDirParts = []string{flywheelDirName, "flow", "runs"}

// validRunRecordID は、契約の実行の外部の run の ID が 1 つのパスの要素として正しいかを返す（空・空白だけ・`.`・`..`・区切り・NUL を含むものは正しくない）。
func validRunRecordID(id string) bool {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return false
	}
	return !strings.ContainsAny(id, "/\\\x00") && filepath.Base(id) == id
}

// runRecordLocation は、契約の実行の外部の run の ID から、その待ちの実行の記録の場所（ワークスペースの根からの相対。末尾は `/`）を組み立てる。
// 場所は flywheel が ID から作る（委譲先が書いた場所は使わない）。ID が 1 つのパスの要素として正しくなければ、場所は無い（空と false）。
func runRecordLocation(externalRunID string) (string, bool) {
	if !validRunRecordID(externalRunID) {
		return "", false
	}
	return filepath.ToSlash(filepath.Join(append(slices.Clone(runRecordsDirParts), externalRunID)...)) + "/", true
}

// runRecordBasisCounts は、根拠の場所 path が、その待ちの実行の記録の場所 runRecordDir（runRecordLocation の値）の下の通常のファイルとして、
// 数えられるかを返す。root はワークスペースの根。リンクを解決した後の場所が、実行の記録のディレクトリの下に無いもの・通常のファイルでないもの・存在しないものは数えない。
// 実行の記録のディレクトリ自身とその祖先も、リンクを解決した後が、解決したワークスペースの根の下の .flywheel/flow/runs/<外部の run の ID> そのものでなければ数えない（ワークスペースの外・ほかの run へのリンクも数えない）。
// 場所の内外は、親のディレクトリが同じファイルかで比べる（大文字と小文字を区別しないファイルシステムで、書き方を変えて抜けさせない）。
func runRecordBasisCounts(root, runRecordDir, path string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(root) == "" || strings.TrimSpace(runRecordDir) == "" {
		return false
	}
	runDir := filepath.Join(root, filepath.FromSlash(runRecordDir))
	realRunDir, err := filepath.EvalSymlinks(runDir)
	if err != nil {
		return false
	}
	if realRunDir, err = filepath.Abs(realRunDir); err != nil {
		return false
	}
	if info, err := os.Stat(realRunDir); err != nil || !info.IsDir() {
		return false
	}
	// 実行の記録のディレクトリ自身と、その祖先（.flywheel・flow・runs）にリンクがあって、解決した後の場所が、解決したワークスペースの根の下の
	// <置き場>/<外部の run の ID> そのものでなければ数えない（ワークスペースの外・置き場の外・ほかの run を指すリンクを断つ。名前は大文字と小文字を区別して比べる）。
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	if realRoot, err = filepath.Abs(realRoot); err != nil {
		return false
	}
	wantRunDir := filepath.Join(append(append([]string{realRoot}, runRecordsDirParts...), filepath.Base(filepath.FromSlash(strings.TrimSuffix(runRecordDir, "/"))))...)
	if realRunDir != wantRunDir {
		return false
	}
	target := path
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return false
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return false
	}
	_, ok := partsBelow(resolved, realRunDir)
	return ok
}

// isUnderStoreDir は、書かれた場所 target（リンクを解決する前）が、root 直下のストアの置き場の下かを返す。
func isUnderStoreDir(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return isStoreDirName(strings.Split(rel, string(filepath.Separator))[0])
}

// specBasisScope は下書きの問いの根拠の場所を分ける、宣言から作る場所の一覧（どれもワークスペースから見た相対のパス）。
type specBasisScope struct {
	// TargetBase は記録の対象のリポジトリの元のクローン（slots.base）。
	TargetBase string
	// Excluded は数えない場所: 対象でないリポジトリの元のクローンと、どのリポジトリ（対象を含む）のタスクの作業場所（slots.paths）。
	Excluded []string
}

// specBasisScopeFor は、宣言 conn で対象のリポジトリが target のときの specBasisScope を返す。
func specBasisScopeFor(conn *ConnectorsDeclaration, target string) specBasisScope {
	var out specBasisScope
	if conn == nil {
		return out
	}
	for _, r := range conn.Repos {
		if r.Name == target {
			out.TargetBase = r.Slots.Base
		} else if r.Slots.Base != "" {
			out.Excluded = append(out.Excluded, r.Slots.Base)
		}
		out.Excluded = append(out.Excluded, r.Slots.Paths...)
	}
	return out
}

// specBasisCounts は、下書きの問いの答えの根拠の場所 path が、根拠として数えられるかを返す。root はワークスペースの根。
// 数えるのは、リンクを解決した後の場所が、ワークスペースの中の通常のファイルであるものだけ。次の順に決める（順を変えない）:
// ①対象のリポジトリの元のクローンの下は、.git の下でなければ数える ②scope.Excluded の下は数えない
// ③ストアの置き場の下は数えない ④そのほかは数える。
// 場所の内外は、親のディレクトリが同じファイルかで比べる（大文字と小文字を区別しないファイルシステムで、書き方を変えて抜けさせない）。
func specBasisCounts(root string, scope specBasisScope, path string) bool {
	resolved, ok := resolveWorkspaceFile(root, path)
	if !ok {
		return false
	}
	if scope.TargetBase != "" {
		if counts, under := countsUnderTargetBase(root, scope.TargetBase, resolved); under {
			return counts
		}
	}
	for _, dir := range append(slices.Clone(scope.Excluded), flywheelDirName) {
		if _, ok := partsBelow(resolved, inWorkspace(root, dir)); ok {
			return false
		}
	}
	return true
}

// partsBelow は、リンクを解決した絶対パス resolved がディレクトリ dir の下なら、dir からの要素の並びを返す。
func partsBelow(resolved, dir string) ([]string, bool) {
	want, err := os.Stat(dir)
	if err != nil || !want.IsDir() {
		return nil, false
	}
	var parts []string
	for cur := resolved; ; {
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil, false
		}
		parts = append([]string{filepath.Base(cur)}, parts...)
		if info, err := os.Stat(parent); err == nil && os.SameFile(info, want) {
			return parts, true
		}
		cur = parent
	}
}
