package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReplySchemaSubset(t *testing.T) {
	schema, err := compileSchema(json.RawMessage(`{"$defs":{"kind":{"enum":["a","b"]}},"type":"object",
		"properties":{"k":{"$ref":"#/$defs/kind"},"n":{"type":"number","exclusiveMaximum":1},"s":{"type":"string","maxLength":2},
		"list":{"type":"array","minItems":1,"items":{"anyOf":[{"type":"integer"},{"type":"null"}]}},"c":{"const":"x"}},
		"additionalProperties":{"type":"boolean"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for reply, want := range map[string]string{
		`{"k":"a","n":0.5,"s":"中文","list":[1,null],"c":"x","extra":true}`: "",
		`{"k":"c"}`:               `$.k: should be one of ["a","b"]`,
		`{"n":1}`:                 "$.n: should be less than 1",
		`{"s":"abc"}`:             "$.s: should be at most 2 characters",
		`{"list":[]}`:             "$.list: should have at least 1 items, has 0",
		`{"list":[1.5]}`:          "$.list[0]: matches none of anyOf",
		`{"c":"y"}`:               `$.c: should be "x"`,
		`{"extra":1}`:             "$.extra: should be boolean, is a number",
		`[1]`:                     "$: should be object, is an array",
		`好的：{"k":"b"} 就这样`:        "",
		"```\n{\"k\":\"a\"}\n```": "",
	} {
		v, err := decodeReply(reply)
		if err != nil {
			t.Fatalf("%s: %v", reply, err)
		}
		got := validateSchema(schema, schema, v, "$", 0)
		if (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q", reply, got, want)
		}
	}
	if _, err := decodeReply("没有 JSON"); err == nil {
		t.Fatal("no JSON decoded")
	}
}
