package output_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

func TestJSONFormatter_Object(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewJSONFormatter(&buf, false)

	data := map[string]string{"name": "test"}
	err := f.WriteObject(data)
	require.NoError(t, err)

	var result map[string]interface{}
	err = json.Unmarshal(buf.Bytes(), &result)
	require.NoError(t, err)
	assert.Equal(t, "test", result["data"].(map[string]interface{})["name"])
}

func TestJSONFormatter_Object_Quiet(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewJSONFormatter(&buf, true)

	data := map[string]string{"name": "test"}
	err := f.WriteObject(data)
	require.NoError(t, err)

	var result map[string]interface{}
	err = json.Unmarshal(buf.Bytes(), &result)
	require.NoError(t, err)
	assert.Equal(t, "test", result["name"])
}

func TestJSONFormatter_List(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewJSONFormatter(&buf, false)

	items := []map[string]string{{"name": "a"}, {"name": "b"}}
	err := f.WriteList(items, nil)
	require.NoError(t, err)

	var result map[string]interface{}
	err = json.Unmarshal(buf.Bytes(), &result)
	require.NoError(t, err)
	assert.Len(t, result["data"], 2)
}

func TestJSONFormatter_ListWithCursor(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewJSONFormatter(&buf, false)

	items := []map[string]string{{"name": "a"}}
	cursor := &output.Cursor{Next: "2024-01-15T10:29:00Z", HasMore: true}
	err := f.WriteList(items, cursor)
	require.NoError(t, err)

	var result map[string]interface{}
	err = json.Unmarshal(buf.Bytes(), &result)
	require.NoError(t, err)
	c := result["cursor"].(map[string]interface{})
	assert.Equal(t, "2024-01-15T10:29:00Z", c["next"])
	assert.Equal(t, true, c["has_more"])
}

func TestJSONFormatter_Error(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewJSONFormatter(&buf, false)

	err := f.WriteError("auth_expired", "Session expired, run ostra login")
	require.NoError(t, err)

	var result map[string]interface{}
	err = json.Unmarshal(buf.Bytes(), &result)
	require.NoError(t, err)
	e := result["error"].(map[string]interface{})
	assert.Equal(t, "auth_expired", e["code"])
}

func TestTableFormatter_Table(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewTableFormatter(&buf)

	err := f.WriteTable(
		[]string{"ID", "Name"},
		[][]string{{"1", "test"}, {"2", "other"}},
	)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "test")
	assert.Contains(t, buf.String(), "other")
}

func TestCSVFormatter_Table(t *testing.T) {
	var buf bytes.Buffer
	f := output.NewCSVFormatter(&buf)

	err := f.WriteTable(
		[]string{"ID", "Name"},
		[][]string{{"1", "test"}},
	)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "ID,Name")
	assert.Contains(t, buf.String(), "1,test")
}

func TestResolveFormat(t *testing.T) {
	assert.Equal(t, "json", output.ResolveFormat("json", false))
	assert.Equal(t, "csv", output.ResolveFormat("csv", true))
	assert.Equal(t, "table", output.ResolveFormat("", true))
	assert.Equal(t, "json", output.ResolveFormat("", false))
}
