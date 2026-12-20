package localext

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"gopkg.in/yaml.v3"
)

var memoryCardLink = lazyre.New(`\[((?:\\.|[^\\\]])*)\]\([^)]+\)`)
var memoryCardEscapes = strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]")
var memoryCardUnescapes = strings.NewReplacer("\\\\", "\\", "\\[", "[", "\\]", "]")

// memoryCardNote keeps the exact source bytes for a body-only edit. Metadata changes use the YAML tree so
// unknown fields, nested values and comments survive, including fields that this UI has never seen.
type memoryCardNote struct {
	open, header, close, body string
	root                      *yaml.Node
	document                  *yaml.Node
	editable                  bool
	commentsOnly              bool
}

func readMemoryCardNote(raw string) memoryCardNote {
	n := memoryCardNote{body: raw, root: &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}, editable: true}
	first, rest, found := strings.Cut(raw, "\n")
	if !found || strings.TrimRight(strings.TrimPrefix(first, "\ufeff"), " \t\r") != "---" {
		return n
	}
	start := 0
	for line := range strings.SplitAfterSeq(rest, "\n") {
		marker := strings.TrimRight(line, " \t\r\n")
		if marker != "---" && marker != "..." {
			start += len(line)
			continue
		}
		n.open, n.header, n.close, n.body = first+"\n", rest[:start], line, rest[start+len(line):]
		if strings.TrimSpace(n.header) == "" {
			return n
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(n.header), &doc); err != nil {
			n.root, n.editable = nil, false
		} else if len(doc.Content) == 1 {
			n.root = doc.Content[0]
			n.document = &doc
			n.editable = memoryFieldsEditable(n.root)
		} else {
			n.commentsOnly = true
		}
		return n
	}
	return n
}

func memoryField(node *yaml.Node, key string) *yaml.Node {
	if node != nil && node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if k := node.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
				return node.Content[i+1]
			}
		}
	}
	return nil
}

func memoryString(node *yaml.Node, key string) string {
	if value := memoryField(node, key); value != nil && value.Kind == yaml.ScalarNode && value.ShortTag() == "!!str" {
		return value.Value
	}
	return ""
}

// Ambiguous or shared values are left exactly as they were. Their body is still editable.
func memoryFieldsEditable(root *yaml.Node) bool {
	if root.Kind != yaml.MappingNode || root.Anchor != "" {
		return false
	}
	meta := memoryField(root, "metadata")
	if meta != nil && (meta.Kind != yaml.MappingNode || meta.Anchor != "") {
		return false
	}
	for _, pair := range []struct {
		parent *yaml.Node
		keys   []string
	}{{root, []string{"name", "title", "type", "metadata"}}, {meta, []string{"type"}}} {
		if pair.parent == nil {
			continue
		}
		for _, key := range pair.keys {
			count := 0
			for i := 0; i < len(pair.parent.Content); i += 2 {
				k, v := pair.parent.Content[i], pair.parent.Content[i+1]
				if k.Value != key {
					continue
				}
				count++
				if count > 1 || v.Anchor != "" || key != "metadata" && (v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" && v.ShortTag() != "!!null") {
					return false
				}
			}
		}
	}
	return true
}

func memoryCardLinkParts(line, name string) []int {
	for _, match := range memoryCardLink.FindAllStringSubmatchIndex(line, -1) {
		if memoryIndexLinks(line[match[0]:match[1]], name) {
			return match
		}
	}
	return nil
}

func memoryCardRevision(content, line string) string {
	sum := sha256.Sum256([]byte(line + "\n" + content))
	return hex.EncodeToString(sum[:])
}

func (n memoryCardNote) card(name, raw, line string) assistantwire.MemoryCard {
	var title, hook string
	if parts := memoryCardLinkParts(line, name); parts != nil {
		title = memoryCardUnescapes.Replace(line[parts[2]:parts[3]])
		hook = strings.TrimLeft(line[parts[1]:], " \t—–-:")
	}
	return assistantwire.MemoryCard{
		Title:        memoryText(title, memoryString(n.root, "title"), memoryString(n.root, "name"), memoryCardFileTitle(name)),
		Category:     strings.TrimSpace(memoryString(n.categoryParent(), "type")),
		Description:  memoryText(memoryString(n.root, "description"), hook),
		Body:         strings.Trim(strings.ReplaceAll(n.body, "\r\n", "\n"), "\n"),
		Revision:     memoryCardRevision(raw, line),
		EditMetadata: n.editable,
	}
}

func memoryText(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func (n memoryCardNote) categoryParent() *yaml.Node {
	if meta := memoryField(n.root, "metadata"); meta != nil && memoryField(n.root, "type") == nil {
		return meta
	}
	return n.root
}

func memoryCardFileTitle(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSuffix(name, ".md"), "-", " "), "_", " ")
}

func MemoryCards(files []MemoryFile) []MemoryFile {
	var index string
	for _, file := range files {
		if file.Name == memoryIndexName {
			index = file.Content
			break
		}
	}
	out := make([]MemoryFile, 0, len(files))
	for _, file := range files {
		if file.Name == memoryIndexName {
			continue
		}
		line, _ := memoryIndexLineOf(index, file.Name)
		card := readMemoryCardNote(file.Content).card(file.Name, file.Content, line)
		if !memoryNameRe.MatchString(file.Name) || !file.regular || !utf8.ValidString(file.Content) {
			card.Revision, card.EditMetadata = "", false
		}
		file.Card, file.Content = &card, ""
		out = append(out, file)
	}
	slices.SortStableFunc(out, func(a, b MemoryFile) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out
}

func setMemoryString(node *yaml.Node, key, text string) {
	if value := memoryField(node, key); value != nil {
		value.Tag, value.Value = "!!str", text
		return
	}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text})
}

func (n *memoryCardNote) apply(edit assistantwire.MemoryEdit, card assistantwire.MemoryCard) error {
	changeTitle := edit.Title != nil && strings.TrimSpace(*edit.Title) != card.Title
	changeCategory := edit.Category != nil && *edit.Category != card.Category
	if changeTitle || changeCategory {
		if !n.editable {
			return memoryCardRefusal(assistantwire.MemoryMetadataUnavailable)
		}
		if changeTitle {
			title := strings.TrimSpace(*edit.Title)
			if title == "" || utf8.RuneCountInString(title) > 200 || strings.ContainsFunc(title, unicode.IsControl) {
				return memoryCardRefusal(assistantwire.MemoryEditInvalid)
			}
			key := "name"
			if memoryField(n.root, "title") != nil {
				key = "title"
			}
			setMemoryString(n.root, key, title)
		}
		if changeCategory {
			switch *edit.Category {
			case "", "user", "feedback", "project", "reference":
			default:
				return memoryCardRefusal(assistantwire.MemoryEditInvalid)
			}
			setMemoryString(n.categoryParent(), "type", *edit.Category)
		}
		// YAML keeps comments before and after the mapping on the document itself.
		node := n.root
		if n.document != nil {
			node = n.document
		}
		header, err := yaml.Marshal(node)
		if err != nil {
			return memoryCardRefusal(assistantwire.MemoryMetadataUnavailable)
		}
		text := string(header)
		if strings.HasSuffix(n.open, "\r\n") {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		if n.commentsOnly {
			text = n.header + text
		}
		n.header = text
		if n.open == "" {
			n.open, n.close = "---\n", "---\n"
		}
	}
	if edit.Body != nil && *edit.Body != card.Body {
		if strings.ContainsRune(*edit.Body, 0) {
			return memoryCardRefusal(assistantwire.MemoryEditInvalid)
		}
		body := strings.ReplaceAll(*edit.Body, "\r\n", "\n")
		leading := n.body[:len(n.body)-len(strings.TrimLeft(n.body, "\r\n"))]
		trailing := ""
		if middle := strings.TrimLeft(n.body, "\r\n"); middle != "" {
			trailing = middle[len(strings.TrimRight(middle, "\r\n")):]
		}
		if strings.Contains(n.open+n.body, "\r\n") {
			body = strings.ReplaceAll(body, "\n", "\r\n")
		}
		// A note without a header can contain a literal frontmatter delimiter at the start of its new text.
		// Give it an empty header so this text comes back as the body on the next read.
		first, _, _ := strings.Cut(body, "\n")
		if n.open == "" && strings.TrimRight(strings.TrimPrefix(first, "\ufeff"), " \t\r") == "---" && leading == "" {
			n.open, n.close = "---\n", "---\n"
		}
		if n.close != "" && !strings.HasSuffix(n.close, "\n") {
			n.close += "\n"
		}
		n.body = leading + body + trailing
	}
	return nil
}

func memoryCardRefusal(code string) error { return &rpc.Error{Code: code, Message: code} }

func EditMemoryCard(dir, name string, edit assistantwire.MemoryEdit) (any, error) {
	if name == memoryIndexName || !memoryNameRe.MatchString(name) || edit.Revision == "" {
		return nil, memoryCardRefusal(assistantwire.MemoryEditInvalid)
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, memoryCardRefusal(proto.CodeNotFound)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, memoryCardRefusal(assistantwire.MemoryMetadataUnavailable)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw := string(data)
	indexPath := filepath.Join(dir, memoryIndexName)
	index, err := readMemoryCardIndex(indexPath)
	if err != nil {
		return nil, err
	}
	line, _ := memoryIndexLineOf(index, name)
	note := readMemoryCardNote(raw)
	card := note.card(name, raw, line)
	if !utf8.Valid(data) || edit.Revision != card.Revision {
		return nil, memoryCardRefusal(assistantwire.MemoryEditConflict)
	}
	if err := note.apply(edit, card); err != nil {
		return nil, err
	}
	updated := note.open + note.header + note.close + note.body
	nextIndex := index
	if edit.Title != nil && strings.TrimSpace(*edit.Title) != card.Title {
		lines := strings.Split(index, "\n")
		for i, old := range lines {
			if parts := memoryCardLinkParts(old, name); parts != nil {
				lines[i] = old[:parts[2]] + memoryCardEscapes.Replace(strings.TrimSpace(*edit.Title)) + old[parts[3]:]
			}
		}
		nextIndex = strings.Join(lines, "\n")
	}
	if updated != raw || nextIndex != index {
		if err := writeMemoryCard(path, raw, updated, indexPath, index, nextIndex); err != nil {
			return nil, err
		}
		info, err = os.Stat(path)
		if err != nil {
			return nil, err
		}
	}
	line, _ = memoryIndexLineOf(nextIndex, name)
	card = note.card(name, updated, line)
	return MemoryFile{Name: name, Card: &card, UpdatedAt: info.ModTime().UTC()}, nil
}

func readMemoryCardIndex(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", memoryCardRefusal(assistantwire.MemoryMetadataUnavailable)
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func writeMemoryCard(path, before, after, indexPath, index, nextIndex string) error {
	// The node's memory lock serializes app edits and dreaming. Agents can write the files directly,
	// so re-read both before replacing either file.
	now, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	currentIndex, err := readMemoryCardIndex(indexPath)
	if err != nil {
		return err
	}
	if string(now) != before || currentIndex != index {
		return memoryCardRefusal(assistantwire.MemoryEditConflict)
	}
	if nextIndex != index {
		if err := WriteAtomic(indexPath, []byte(nextIndex)); err != nil {
			return err
		}
	}
	if after == before {
		return nil
	}
	if err := WriteAtomic(path, []byte(after)); err != nil {
		if current, readErr := readMemoryCardIndex(indexPath); nextIndex != index && readErr == nil && current == nextIndex {
			err = errors.Join(err, WriteAtomic(indexPath, []byte(index)))
		}
		return err
	}
	return nil
}
