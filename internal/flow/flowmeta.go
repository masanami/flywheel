package flow

// flow.json（フォルダーの形の定義の表示名と派生元）の読み取りと検査。無くてもよい。キーは閉じた集合で、
// 知らないキー・JSON として読めない・値の形が違うものは、その定義の検査の誤り。

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// flowMetaFile はフォルダーの形の定義の表示名と派生元のファイル。
const flowMetaFile = "flow.json"

// maxDisplayNameRunes は表示名の長さの上限（文字数）。
const maxDisplayNameRunes = 100

// derivedFrom は flow.json の derived_from（どのフローのどの中身から複製したか）。書いていないキーは空。
type derivedFrom struct {
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Source          string `json:"source"` // builtin | workspace
	Layout          string `json:"layout"` // builtin | file | folder
	ContentSHA256   string `json:"content_sha256"`
	Lineage         string `json:"lineage"`
	FlywheelVersion string `json:"flywheel_version"`
	CopiedAt        string `json:"copied_at"`
}

// skillRecord は flow.json の skills の 1 件（取り込んだスキルのコピー元の記録）。ハッシュ（sha256・content_sha256）には入れない。
type skillRecord struct {
	Source          string `json:"source"`
	ContentSHA256   string `json:"content_sha256"`
	ImportedAt      string `json:"imported_at"`
	FlywheelVersion string `json:"flywheel_version"`
}

// flowMeta は flow.json の中身。書いていないものは空（DerivedFrom は nil、Skills は nil）。
type flowMeta struct {
	DisplayName string
	DerivedFrom *derivedFrom
	// Skills はスキルの名前 → コピー元の記録。フォルダーの無い記録も入る（誤りにしない）。
	Skills map[string]skillRecord
}

// readFlowMeta は置き場（flowsDir）のフォルダー name の flow.json を読む。無ければ空。誤りがあれば、空と誤りを返す。
func readFlowMeta(flowsDir, name string) (flowMeta, workflow.Problems) {
	data, found, problem := readWorkspaceFile(flowsDir, filepath.Join(name, flowMetaFile))
	if problem != nil {
		return flowMeta{}, workflow.Problems{*problem}
	}
	if !found {
		return flowMeta{}, nil
	}
	meta, msgs := parseFlowMeta(data)
	if len(msgs) == 0 {
		return meta, nil
	}
	var ps workflow.Problems
	for _, m := range msgs {
		ps = append(ps, workflow.Problem{File: filepath.Join(flowsDir, name, flowMetaFile), Msg: m})
	}
	return flowMeta{}, ps
}

// parseFlowMeta は flow.json の中身を読み、誤りの理由を並べて返す。キーは大文字と小文字を区別して照らす
// （構造体への読み込みは区別しないので、map で受ける）。
func parseFlowMeta(data []byte) (flowMeta, []string) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return flowMeta{}, []string{fmt.Sprintf("JSON のオブジェクトとして読めない: %v", err)}
	}
	if top == nil {
		return flowMeta{}, []string{"JSON のオブジェクトでない"}
	}
	var meta flowMeta
	var msgs []string
	for _, key := range sortedRawKeys(top) {
		switch key {
		case "display_name":
			s, ok := jsonString(top[key])
			if !ok {
				msgs = append(msgs, "display_name は文字列にする")
				continue
			}
			if msg := displayNameMsg(s); msg != "" {
				msgs = append(msgs, msg)
				continue
			}
			meta.DisplayName = s
		case "derived_from":
			from, ms := parseDerivedFrom(top[key])
			meta.DerivedFrom = from
			msgs = append(msgs, ms...)
		case "skills":
			skills, ms := parseSkillRecords(top[key])
			meta.Skills = skills
			msgs = append(msgs, ms...)
		default:
			msgs = append(msgs, fmt.Sprintf("知らないキー %q（使えるのは display_name・derived_from・skills）", key))
		}
	}
	return meta, msgs
}

// parseDerivedFrom は derived_from を読む。null は派生元なし。
func parseDerivedFrom(raw json.RawMessage) (*derivedFrom, []string) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, []string{"derived_from はオブジェクトにする"}
	}
	if obj == nil {
		return nil, nil
	}
	from := &derivedFrom{}
	fields := map[string]*string{
		"name": &from.Name, "display_name": &from.DisplayName, "source": &from.Source, "layout": &from.Layout,
		"content_sha256": &from.ContentSHA256, "lineage": &from.Lineage, "flywheel_version": &from.FlywheelVersion, "copied_at": &from.CopiedAt,
	}
	allowed := map[string][]string{
		"source": {runstate.DefinitionBuiltin, runstate.DefinitionWorkspace},
		"layout": {layoutBuiltin, layoutFile, layoutFolder},
	}
	var msgs []string
	for _, key := range sortedRawKeys(obj) {
		dst, known := fields[key]
		if !known {
			msgs = append(msgs, fmt.Sprintf("derived_from の知らないキー %q", key))
			continue
		}
		s, ok := jsonString(obj[key])
		if !ok {
			msgs = append(msgs, fmt.Sprintf("derived_from.%s は文字列にする", key))
			continue
		}
		if values := allowed[key]; values != nil && !slices.Contains(values, s) {
			msgs = append(msgs, fmt.Sprintf("derived_from.%s は %s のどれかにする（%q）", key, strings.Join(values, "・"), s))
			continue
		}
		*dst = s
	}
	return from, msgs
}

// parseSkillRecords は skills（スキルの名前 → 記録）を読む。null はオブジェクトでないので誤り。
func parseSkillRecords(raw json.RawMessage) (map[string]skillRecord, []string) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, []string{"skills はオブジェクトにする"}
	}
	out := map[string]skillRecord{}
	var msgs []string
	for _, name := range sortedRawKeys(obj) {
		if !flowName.MatchString(name) {
			msgs = append(msgs, fmt.Sprintf("skills のスキルの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", name))
			continue
		}
		var rec map[string]json.RawMessage
		if err := json.Unmarshal(obj[name], &rec); err != nil || rec == nil {
			msgs = append(msgs, fmt.Sprintf("skills.%s はオブジェクトにする", name))
			continue
		}
		var r skillRecord
		fields := map[string]*string{"source": &r.Source, "content_sha256": &r.ContentSHA256, "imported_at": &r.ImportedAt, "flywheel_version": &r.FlywheelVersion}
		for _, key := range sortedRawKeys(rec) {
			dst, known := fields[key]
			if !known {
				msgs = append(msgs, fmt.Sprintf("skills.%s の知らないキー %q", name, key))
				continue
			}
			v, ok := jsonString(rec[key])
			if !ok {
				msgs = append(msgs, fmt.Sprintf("skills.%s.%s は文字列にする", name, key))
				continue
			}
			*dst = v
		}
		out[name] = r
	}
	return out, msgs
}

// jsonString は raw が JSON の文字列（null でない）なら、その値を返す。
func jsonString(raw json.RawMessage) (string, bool) {
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil || s == nil {
		return "", false
	}
	return *s, true
}

// displayNameMsg は表示名が規則に合わなければ、その理由を返す。
func displayNameMsg(s string) string {
	switch {
	case strings.TrimSpace(s) == "":
		return "display_name が空（空白だけ）"
	case strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == ' ' || r == ' ' }):
		return "display_name に改行か制御文字を含められない"
	case utf8.RuneCountInString(s) > maxDisplayNameRunes:
		return fmt.Sprintf("display_name は %d 文字以下にする", maxDisplayNameRunes)
	}
	return ""
}

func sortedRawKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
