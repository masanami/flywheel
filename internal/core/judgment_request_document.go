package core

import (
	"fmt"
	"strings"
)

// このファイルは、分類の判断点（J1）と計画を作る判断点（J2）の入力のデータの区画「要求の文書」を組み立てる
// （docs/features/request-document.md §判断点の入力）。要求の文書は読むだけで、判断点の実行は書き換えない。

// requestDocumentSectionLabel は区画「要求の文書」の見出し。要求の文書が無い課題では区画を作らない。
const requestDocumentSectionLabel = "要求の文書"

// 解決の 4（課題自身の取り込み元の Issue の本文）で、本文を区画に重ねない代わりに書く、本文のある場所。
const (
	requestDocumentBodyAtJ1 = "本文は区画「課題」の説明にある（同じ本文をここへ重ねない）"
	requestDocumentBodyAtJ2 = "本文は区画「" + labelUpstreamIssue + "」（取り込み元の Issue の本文）にある（同じ本文をここへ重ねない）"
)

// formatJudgmentRequestDocumentSection は課題が読む要求の文書を、判断点の入力の区画の本文にする。doc が nil なら空文字列（区画を作らない）。
// 中身は種類・出どころ（要求の記録の ID・Issue の外部キーと URL）と本文の全文。
// 種類 issue のうち要求の記録を経ないもの（解決の 4。本文は課題の説明が同じ）は本文を入れず、bodyElsewhere に本文のある場所を書く。
func formatJudgmentRequestDocumentSection(doc *RequestDocument, bodyElsewhere string) string {
	if doc == nil {
		return ""
	}
	var b strings.Builder
	switch doc.Kind {
	case RequestDocumentKindChallenge:
		b.WriteString("種類: 課題自身の要求の文書 (challenge)\n")
	case RequestDocumentKindRequirement:
		b.WriteString("種類: 要求の記録の要求の文書 (requirement)\n")
	default:
		b.WriteString("種類: 取り込んだ Issue の本文 (issue)\n")
	}
	if doc.RequirementID != nil {
		fmt.Fprintf(&b, "出どころ: 要求の記録 %s\n", *doc.RequirementID)
	}
	if doc.ExternalKey != nil {
		fmt.Fprintf(&b, "出どころ: Issue %s\n", *doc.ExternalKey)
	}
	if doc.URL != nil {
		fmt.Fprintf(&b, "URL: %s\n", *doc.URL)
	}
	if doc.Kind == RequestDocumentKindIssue && doc.RequirementID == nil {
		b.WriteString("本文: " + bodyElsewhere)
		return b.String()
	}
	b.WriteString("本文:\n")
	b.WriteString(doc.Body)
	return b.String()
}

// withRequestDocumentSection は、区画の一覧の先頭の区画「課題」の次に、区画「要求の文書」を差し込む。doc が nil なら sections を変えない。
func withRequestDocumentSection(sections []JudgmentDataSection, doc *RequestDocument, bodyElsewhere string) []JudgmentDataSection {
	text := formatJudgmentRequestDocumentSection(doc, bodyElsewhere)
	if text == "" {
		return sections
	}
	out := make([]JudgmentDataSection, 0, len(sections)+1)
	out = append(out, sections[0], JudgmentDataSection{Label: requestDocumentSectionLabel, Content: text})
	return append(out, sections[1:]...)
}
