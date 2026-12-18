package data_test

import (
	"testing"

	. "github.com/nojyerac/semaphore/data"
)

// FuzzPayloadUnmarshal feeds arbitrary bytes through the strategy JSON unmarshal
// path (Strategy.Scan) and on into the protobuf conversion (ToProto). Malformed
// input must return an error or a valid result; it must never panic.
func FuzzPayloadUnmarshal(f *testing.F) {
	seeds := []string{
		`{"type":"percentage_rollout","payload":{"percentage":42}}`,
		`{"type":"user_targeting","payload":{"user_ids":["u1","u2"]}}`,
		`{"type":"group_targeting","payload":{"group_ids":["g1"]}}`,
		`{"type":"unknown","payload":{}}`,
		`{"type":"percentage_rollout","payload":null}`,
		`{"type":"percentage_rollout"}`,
		`{"type":"user_targeting","payload":{"user_ids":"not-a-list"}}`,
		`{"type":"percentage_rollout","payload":{"percentage":"NaN"}}`,
		`{}`,
		`null`,
		`[]`,
		`{"type":`,
		``,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		var s Strategy
		if err := s.Scan(raw); err != nil {
			return
		}
		// Converting to proto must not panic regardless of payload contents.
		_, _ = s.ToProto()
	})
}
