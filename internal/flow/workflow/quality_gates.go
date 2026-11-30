package workflow

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// QualityGates はワークスペースで管理する、リポジトリごとの検査の宣言。
// コマンドはシェル式ではなく argv で扱う。短いコマンドは空白区切りでも書ける。
type QualityGates struct {
	Quality   [][]string `json:"quality"`
	Promotion [][]string `json:"promotion"`
}

type qualityGateCommands [][]string

func (c *qualityGateCommands) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode || len(node.Content) == 0 {
		return fmt.Errorf("quality gate must be a non-empty command list")
	}
	for i, item := range node.Content {
		var args []string
		switch item.Kind {
		case yaml.ScalarNode:
			if item.Tag != "!!str" || strings.ContainsAny(item.Value, "'\";|&<>`") || strings.Contains(item.Value, "$(") {
				return fmt.Errorf("command %d: use separate commands or an argv list, not shell syntax", i+1)
			}
			args = strings.Fields(item.Value)
		case yaml.SequenceNode:
			for _, arg := range item.Content {
				if arg.Kind != yaml.ScalarNode || arg.Tag != "!!str" {
					return fmt.Errorf("command %d: arguments must be strings", i+1)
				}
				args = append(args, arg.Value)
			}
		default:
			return fmt.Errorf("command %d: expected a string or argv list", i+1)
		}
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return fmt.Errorf("command %d: executable is empty", i+1)
		}
		for _, arg := range args {
			if strings.ContainsAny(arg, "\x00\r\n") {
				return fmt.Errorf("command %d: invalid control character", i+1)
			}
		}
		*c = append(*c, args)
	}
	return nil
}

var qualityGateRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// ParseQualityGates は全宣言を検証し、owner/name を小文字に正規化して返す。
func ParseQualityGates(data []byte) (map[string]QualityGates, string, error) {
	type entry struct {
		Quality   yaml.Node `yaml:"quality"`
		Promotion yaml.Node `yaml:"promotion"`
	}
	var doc struct {
		Repositories map[string]entry `yaml:"repositories"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, "", err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, "", fmt.Errorf("expected exactly one YAML document")
	}
	if doc.Repositories == nil {
		return nil, "", fmt.Errorf("repositories is required")
	}
	out := make(map[string]QualityGates, len(doc.Repositories))
	for repo, e := range doc.Repositories {
		if !qualityGateRepo.MatchString(repo) {
			return nil, "", fmt.Errorf("repository %q must be owner/name", repo)
		}
		id := strings.ToLower(repo)
		if _, ok := out[id]; ok {
			return nil, "", fmt.Errorf("duplicate repository %q", repo)
		}
		if e.Quality.Kind == 0 {
			return nil, "", fmt.Errorf("repository %q: quality is required and must not be empty", repo)
		}
		var quality, promotion qualityGateCommands
		if err := quality.UnmarshalYAML(&e.Quality); err != nil {
			return nil, "", fmt.Errorf("repository %q quality: %w", repo, err)
		}
		if e.Promotion.Kind == 0 {
			promotion = quality
		} else if err := promotion.UnmarshalYAML(&e.Promotion); err != nil {
			return nil, "", fmt.Errorf("repository %q promotion: %w", repo, err)
		}
		out[id] = QualityGates{Quality: quality, Promotion: promotion}
	}
	return out, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
