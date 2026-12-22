package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChangeJSON(t *testing.T) {
	var text Change[string]
	for _, invalid := range []string{
		`{}`, `{"old":""}`, `{"new":""}`, `{"old":null,"new":""}`, `{"old":"","new":null}`,
	} {
		require.Error(t, json.Unmarshal([]byte(invalid), &text))
	}
	require.NoError(t, json.Unmarshal([]byte(`{"old":"标题","new":""}`), &text))
	require.Equal(t, Change[string]{Old: "标题", New: ""}, text)
	var flag Change[bool]
	require.NoError(t, json.Unmarshal([]byte(`{"old":true,"new":false}`), &flag))
	require.Equal(t, Change[bool]{Old: true, New: false}, flag)
	var count Change[int]
	require.NoError(t, json.Unmarshal([]byte(`{"old":0,"new":1}`), &count))
	data, err := json.Marshal(count)
	require.NoError(t, err)
	require.JSONEq(t, `{"old":0,"new":1}`, string(data))
}
