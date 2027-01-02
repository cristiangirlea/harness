package kernel

import (
	"encoding/json"
	"testing"
)

func TestUnmarshalExact(t *testing.T) {
	const sent = `{"list":[9007199254740993,0.10,-0],"size":1e400}`
	var got map[string]any
	if err := UnmarshalExact([]byte(" "+sent+"\n"), &got); err != nil {
		t.Fatal(err)
	}
	if back, err := json.Marshal(got); err != nil || string(back) != sent {
		t.Errorf("round trip = %s (err %v), want %s", back, err, sent)
	}

	for _, bad := range []string{``, `{`, `{} {}`, `{}x`, `{"n":01}`, `[]`} {
		var into map[string]any
		want := json.Unmarshal([]byte(bad), &into) != nil
		if err := UnmarshalExact([]byte(bad), &into); err == nil || !want {
			t.Errorf("UnmarshalExact(%q) = %v, want an error as json.Unmarshal gives", bad, err)
		}
	}
}
