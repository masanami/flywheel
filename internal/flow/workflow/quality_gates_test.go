package workflow

import (
	"reflect"
	"testing"
)

func TestParseQualityGates(t *testing.T) {
	data := []byte(`repositories:
  Org/repo:
    quality:
      - npm run lint
      - [make, -f, "${workspace}/file with spaces.mk", check]
  org/other:
    quality: [go test ./...]
    promotion: [make gate]
`)
	gates, hash, err := ParseQualityGates(data)
	if err != nil || len(hash) != 64 {
		t.Fatalf("parse: %v, %q", err, hash)
	}
	want := [][]string{{"npm", "run", "lint"}, {"make", "-f", "${workspace}/file with spaces.mk", "check"}}
	if g := gates["org/repo"]; !reflect.DeepEqual(g.Quality, want) || !reflect.DeepEqual(g.Promotion, want) {
		t.Fatalf("quality/fallback: %+v", g)
	}
	if got := gates["org/other"].Promotion; !reflect.DeepEqual(got, [][]string{{"make", "gate"}}) {
		t.Fatalf("promotion: %v", got)
	}
}

func TestParseQualityGatesRejectsInvalid(t *testing.T) {
	for _, input := range []string{
		"", "{}",
		"repositories: {org/repo: {quality: []}}",
		"repositories: {org/repo: {promotion: [make gate]}}",
		"repositories: {org/repo: {quality: [make check], promotion: []}}",
		"repositories: {org/repo: {quality: [make check], promotion: null}}",
		"repositories: {org/repo: {quality: [make check], unknown: true}}",
		"repositories: {repo: {quality: [make check]}}",
		"repositories: {org/repo: {quality: [[make, 1]]}}",
		"repositories: {org/repo: {quality: [true]}}",
		"repositories: {org/repo: {quality: ['make check && make test']}}",
		"repositories: {org/repo: {quality: [make check]}, Org/Repo: {quality: [make test]}}",
		"repositories: {org/repo: {quality: [make check]}, org/repo: {quality: [make test]}}",
		"repositories: {}\n---\nrepositories: {}",
	} {
		t.Run(input, func(t *testing.T) {
			if _, _, err := ParseQualityGates([]byte(input)); err == nil {
				t.Fatal("invalid declaration was accepted")
			}
		})
	}
}
