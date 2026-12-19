// Package anchorwire owns the anchor JSON records and KB-facing ports shared by validation, persistence, HTTP,
// derivation and context injection. Application behavior stays in the parent spaceanchor package.
//
//persona:layer contract
package anchorwire

import "encoding/json"

// Relation is one directed knowledge edge on a card. From and To use the KB's entity references; FromName, ToName
// and Basis are optional display text and evidence. The fields mirror kbwire.Relation's endpoint vocabulary.
type Relation struct {
	From     string `json:"from"`
	Kind     string `json:"kind"`
	To       string `json:"to"`
	FromName string `json:"from_name,omitempty"`
	ToName   string `json:"to_name,omitempty"`
	Basis    string `json:"basis,omitempty"`
}

// Boundary is a confirmed constraint and its provenance. Source is user, decision/<id>, chats/<id>, todo/<id>, or,
// only on an ephemeral derived card, projects/<slug>#pinned.
type Boundary struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// OpenQuestion is an unresolved question. Derivation never creates one.
type OpenQuestion struct {
	Text string `json:"text"`
}

// UnmarshalJSON also accepts a bare string for older or hand-written cards; the canonical stored form is an object.
func (q *OpenQuestion) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &q.Text)
	}
	type plain OpenQuestion
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*q = OpenQuestion(p)
	return nil
}

// Payload is the JSONB part of a stored card.
type Payload struct {
	Projects   []string       `json:"projects"`
	Relations  []Relation     `json:"relations"`
	Boundaries []Boundary     `json:"boundaries"`
	Open       []OpenQuestion `json:"open"`
}

// Card is the complete user-editable card plus read metadata. Payload's fields are flattened in JSON; a nested
// "payload" object is also accepted when decoding.
type Card struct {
	SpaceSlug string `json:"space_slug,omitempty"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Active    bool   `json:"active"`
	Goal      string `json:"goal"`
	Payload
	Revision  int64  `json:"revision,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	UpdatedBy string `json:"updated_by,omitempty"`
	Derived   bool   `json:"derived,omitempty"`
}

// UnmarshalJSON accepts both the flattened card and the persistence-shaped {"payload": {...}} form.
func (c *Card) UnmarshalJSON(data []byte) error {
	type plain Card
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	var nested struct {
		Payload *Payload `json:"payload"`
	}
	if err := json.Unmarshal(data, &nested); err != nil {
		return err
	}
	*c = Card(p)
	if nested.Payload != nil {
		c.Payload = *nested.Payload
	}
	return nil
}

// ContentBytes is the canonical serialized "whole card" size. Server metadata is excluded so a row that was valid
// when written stays readable as its timestamp and actor change. The shape is local to this function rather than a
// second public ID-bearing contract record.
func (c Card) ContentBytes() int {
	if c.Projects == nil {
		c.Projects = []string{}
	}
	if c.Relations == nil {
		c.Relations = []Relation{}
	}
	if c.Boundaries == nil {
		c.Boundaries = []Boundary{}
	}
	if c.Open == nil {
		c.Open = []OpenQuestion{}
	}
	raw, err := json.Marshal(struct {
		ID         string         `json:"id"`
		Title      string         `json:"title"`
		Active     bool           `json:"active"`
		Goal       string         `json:"goal"`
		Projects   []string       `json:"projects"`
		Relations  []Relation     `json:"relations"`
		Boundaries []Boundary     `json:"boundaries"`
		Open       []OpenQuestion `json:"open"`
	}{c.ID, c.Title, c.Active, c.Goal, c.Projects, c.Relations, c.Boundaries, c.Open})
	if err != nil {
		return 1 << 30
	}
	return len(raw)
}
