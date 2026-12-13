package invoker

import (
	"encoding/json"
	"testing"
)

func TestDecodeRunConditions(t *testing.T) {
	t.Parallel()
	c := decodeRunConditions(json.RawMessage(`{"efforts":{"implement":"high"},"elapsed_ms":90500,"interrupted":true,
		"models":{"implement":"model-x"},"plugin_version":"5.3.0","rework_count":6}`))
	if c == nil || c.ReworkCount != 6 || c.ElapsedMS == nil || *c.ElapsedMS != 90500 || !c.Interrupted ||
		c.Models["implement"] != "model-x" || c.Efforts["implement"] != "high" || c.PluginVersion != "5.3.0" {
		t.Fatalf("run conditions = %+v", c)
	}
	for _, raw := range []string{``, `null`, `"x"`, `{"rework_count":-1}`, `{"elapsed_ms":-1}`} {
		if got := decodeRunConditions(json.RawMessage(raw)); got != nil {
			t.Errorf("%q = %+v, want nil", raw, got)
		}
	}
}
