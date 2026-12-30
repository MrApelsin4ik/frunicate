package httpapi

import (
	"encoding/json"

	"p2pcalls/server/internal/httpjson"
)

var (
	writeJSON  = httpjson.Write
	writeError = httpjson.WriteError
	decodeJSON = httpjson.Decode
)

// jsonRawOrEmpty embeds a stored settings blob as a JSON object rather than
// as an escaped string when it's serialized back out.
func jsonRawOrEmpty(raw string) json.RawMessage {
	if raw == "" || !json.Valid([]byte(raw)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(raw)
}

// jsonRawArrayOrEmpty is jsonRawOrEmpty's array-shaped sibling -- used for
// avatars_json, where an empty/invalid stored value should serialize as
// "[]", not "{}".
func jsonRawArrayOrEmpty(raw string) json.RawMessage {
	if raw == "" || !json.Valid([]byte(raw)) {
		return json.RawMessage("[]")
	}
	return json.RawMessage(raw)
}

func marshalStrings(items []string) (string, error) {
	if items == nil {
		items = []string{}
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func marshalSettings(settings map[string]any) (string, error) {
	if settings == nil {
		settings = map[string]any{}
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
