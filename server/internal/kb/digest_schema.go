package kb

import "github.com/nwverse/persona/server/internal/ai"

// Keep the field names and allowed values aligned with the two digest types
// and their prompts. Providers without strict output still use the prompts.
func (*projectDigest) JSONOutputSchema() *ai.Schema {
	return ai.NewSchema("kb_project_digest", []byte(`{
		"type":"object","additionalProperties":false,
		"properties":{
			"summary":{"type":"string"},
			"one_line":{"type":"string"},
			"goal":{"type":"string"},
			"kind":{"type":"string","enum":["short","long"]},
			"status":{"type":"string","enum":["active","paused","done"]},
			"importance":{"type":"string","enum":["P0","P1","P2","P3"]},
			"relevance":{"type":"integer"},
			"tags":{"type":"array","items":{"type":"string"}},
			"keywords":{"type":"array","items":{"type":"string"}}
		},
		"required":["summary","one_line","goal","kind","status","importance","relevance","tags","keywords"]
	}`))
}

func (*chatDigest) JSONOutputSchema() *ai.Schema {
	return ai.NewSchema("kb_chat_digest", []byte(`{
		"type":"object","additionalProperties":false,
		"properties":{
			"summary":{"type":"string"},
			"one_line":{"type":"string"},
			"importance":{"type":"string","enum":["P0","P1","P2","P3"]},
			"relevance":{"type":"integer"},
			"tags":{"type":"array","items":{"type":"string"}},
			"projects":{"type":"array","items":{
				"type":"object","additionalProperties":false,
				"properties":{
					"name":{"type":"string"},
					"kind":{"type":"string","enum":["short","long"]},
					"aliases":{"type":"array","items":{"type":"string"}},
					"update":{"type":"string"},
					"my_role":{"type":"string"}
				},
				"required":["name","kind","aliases","update","my_role"]
			}},
			"people":{"type":"array","items":{
				"type":"object","additionalProperties":false,
				"properties":{"name":{"type":"string"},"note":{"type":"string"}},
				"required":["name","note"]
			}}
		},
		"required":["summary","one_line","importance","relevance","tags","projects","people"]
	}`))
}
