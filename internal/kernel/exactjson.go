package kernel

import (
	"bytes"
	"encoding/json"
)

// UnmarshalExact is json.Unmarshal with numbers in untyped values kept as sent, which float64 would round.
func UnmarshalExact(data []byte, v any) error {
	if !json.Valid(data) {
		// A Decoder takes text after the value and calls cut-off text EOF; Unmarshal refuses both by name.
		return json.Unmarshal(data, new(any))
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}
