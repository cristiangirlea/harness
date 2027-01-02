package kernel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// UnmarshalExact is json.Unmarshal with numbers in untyped values kept as sent, which float64 would round.
func UnmarshalExact(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	// Decode stops after the first value; json.Unmarshal refuses what follows it.
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("extra content after the JSON value")
	}
	return nil
}
