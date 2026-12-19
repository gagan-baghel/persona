package attachments

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/filetransfer"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Attachments (#2437): pictures and files the user gave the assistant, handed to an agent on whichever computer it
// runs. The assistant names them by their paths on its own computer (task_plan, agent_start and agent_send take
// attachments); a path of one written only in the prompt or text counts too, since a model does not always use the
// parameter. On the assistant's computer the paths go to the agent as they are. On another one the manager copies the
// files there first (file.chunk from the assistant's node, file.upload with dest=terminal on the agent's:
// uploads/terminal/<date>/, swept after 7 days) and the text names the copies, so a path that exists only where the
// assistant runs never reaches an agent that cannot open it. A copy that fails does not stop the hand-off: the agent
// is told which named attachment is missing.

// attachmentsMost is how many files one task or message carries.
const attachmentsMost = 8

// attachmentMostBytes is the most one may weigh: what an upload into uploads/terminal takes.
const attachmentMostBytes = proto.MaxTerminalUploadBytes

// appUploadName is the name the node gives a file the app uploads (node/upload.go): <stem>-YYYYMMDD-HHMMSS[-xxxx][.ext].
var appUploadName = lazyre.New(`-\d{8}-\d{6}(-[0-9a-f]{4})?(\.[A-Za-z0-9]+)*$`)

// textPath is an absolute path in a prompt or a message: after a space, a quote, a bracket or a colon (Chinese ones
// too), up to the next of them.
var textPath = lazyre.New(`(?:^|[\s"'“‘(（：:，,、])((?:[A-Za-z]:[/\\]|\\\\|~[/\\]|/)[^\s"'“”‘’()（）<>，。；、,;]+)`) // i18n-ignore: match literal path delimiters in user messages, including Chinese punctuation.

func isHomeAttachmentPath(p string) bool {
	return strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)
}

func hasUnsafeAttachmentPath(p string) bool {
	if strings.ContainsAny(p, "\r\n\x00") || !(proto.NodeAbs(p) || isHomeAttachmentPath(p)) {
		return true
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	if strings.HasSuffix(norm, "/") {
		return true
	}
	windows := proto.WindowsPath(p)
	if windows {
		if strings.HasPrefix(p, `\\`) {
			server, shareAndPath, _ := strings.Cut(norm[2:], "/")
			if server == "" || shareAndPath == "" || strings.HasPrefix(shareAndPath, "/") {
				return true
			}
			norm = norm[2:]
		} else {
			norm = norm[3:]
		}
		// Reject device namespaces, streams and components Windows can reinterpret after trimming.
		if strings.ContainsAny(norm, `:<>"|?*`) {
			return true
		}
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "." || seg == ".." || windows && (strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".")) {
			return true
		}
	}
	return false
}

// Clean trims the paths, drops repeats, and refuses more than attachmentsMost or one that is not
// a valid absolute file path (~/ and ~\ name the home of the assistant's computer).
func Clean(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, p := range in {
		if strings.ContainsAny(p, "\r\n\x00") {
			return nil, fmt.Errorf("attachment %q is not a valid file path", p)
		}
		p = strings.TrimSpace(p)
		if seen[p] {
			continue
		}
		if hasUnsafeAttachmentPath(p) {
			return nil, fmt.Errorf("attachment %q is not a valid file path", p)
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) > attachmentsMost {
		return nil, fmt.Errorf("at most %d attachments at once", attachmentsMost)
	}
	return out, nil
}

// attachmentRules says which paths on the assistant's computer are the user's attachments in conversation self: under
// the node's uploads directory (pictures it saved), in the directory where Claude Code saved this conversation's
// pictures (…/<self>/images/), or a path one of the user's messages carries (a file sent with the app's Files lands in
// the temp directory and its path goes in the message).
type attachmentRules struct {
	home, uploads, self string
	said                func() string
}

func (c *Component) attachmentRules(ctx context.Context, from, self string) attachmentRules {
	r := attachmentRules{self: self}
	if home, dataDir, ok := c.host.Machine(from); ok && home != "" {
		r.home = home
		if dataDir == "" {
			dataDir = proto.NodeJoin(home, ".persona")
		}
		r.uploads = attachmentPathSlashes(proto.NodeJoin(dataDir, "uploads")) + "/"
	}
	var text *string
	r.said = func() string {
		if text == nil {
			t := c.userSaid(ctx, from, self)
			text = &t
		}
		return *text
	}
	return r
}

// resolve expands the computer's home and cleans the path in the node's syntax.
func (r attachmentRules) resolve(p string) string {
	if isHomeAttachmentPath(p) {
		if r.home != "" {
			return proto.NodeJoin(r.home, p[2:])
		}
		p = "~/" + p[2:]
	}
	return proto.NodeClean(p)
}

// attachmentPathSlashes gives boundary and basename checks the node's actual separators.
func attachmentPathSlashes(p string) string {
	if proto.WindowsPath(p) {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// Path boundaries intentionally exclude Han/letter runes so paths like "/Users/张三/etc/passwd" or
// "/home/me/.ssh/id_rsa备份" never falsely match "/etc/passwd" or "/home/me/.ssh/id_rsa".
func isPathLeftBoundary(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("\"'“”‘’()（）<>[]{}「」『』【】《》：:，,。；;、=!?！？`", r) // i18n-ignore: path delimiters in user messages, including Chinese punctuation
}

func isPathRightDelim(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("\"'“”‘’()（）<>[]{}「」『』【】《》：，。；、,;！？!?`", r) // i18n-ignore: path delimiters in user messages, including Chinese punctuation
}

func isPathRightBoundary(rest string) bool {
	if rest == "" {
		return true
	}
	r, n := utf8.DecodeRuneInString(rest)
	if isPathRightDelim(r) {
		return true
	}
	if r == '.' || r == ':' {
		after := rest[n:]
		if after == "" {
			return true
		}
		r2, _ := utf8.DecodeRuneInString(after)
		return isPathRightDelim(r2)
	}
	return false
}

func saidContainsPath(said, candidate string) bool {
	if candidate == "" || hasUnsafeAttachmentPath(candidate) {
		return false
	}
	for off := 0; off < len(said); {
		idx := strings.Index(said[off:], candidate)
		if idx < 0 {
			return false
		}
		pos := off + idx
		leftOK := pos == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(said[:pos])
			leftOK = isPathLeftBoundary(r)
		}
		if leftOK && candidate[0] == '/' && pos >= 2 && filetransfer.IsWindowsAbs(said[pos-2:]) {
			leftOK = false
		}
		if leftOK && isPathRightBoundary(said[pos+len(candidate):]) {
			return true
		}
		off = pos + 1
	}
	return false
}

// saved: p is a file where Persona or Claude Code keeps the user's pictures.
func (r attachmentRules) saved(clean string) bool {
	if hasUnsafeAttachmentPath(clean) {
		return false
	}
	clean = attachmentPathSlashes(clean)
	if r.uploads != "" && strings.HasPrefix(clean, r.uploads) && len(clean) > len(r.uploads) {
		return true
	}
	if r.self != "" && !strings.ContainsAny(r.self, "/\\") && r.self != "." && r.self != ".." {
		marker := "/" + r.self + "/images/"
		if idx := strings.Index(clean, marker); idx >= 0 && len(clean) > idx+len(marker) {
			return true
		}
	}
	return false
}

func (r attachmentRules) saidPath(p, clean string) bool {
	said := r.said()
	if saidContainsPath(said, p) {
		return true
	}
	if clean != p && saidContainsPath(said, clean) {
		return true
	}
	if slash := attachmentPathSlashes(clean); slash != clean && saidContainsPath(said, slash) {
		return true
	}
	if r.home != "" {
		home := attachmentPathSlashes(proto.NodeClean(r.home))
		if rest, ok := strings.CutPrefix(attachmentPathSlashes(clean), strings.TrimSuffix(home, "/")+"/"); home != "/" && ok {
			return saidContainsPath(said, "~/"+rest) || saidContainsPath(said, `~\`+rest) ||
				proto.WindowsPath(clean) && saidContainsPath(said, `~\`+strings.ReplaceAll(rest, "/", `\`))
		}
	}
	return false
}

// given: p may be named as an attachment, a picture saved for the user or a path the user wrote.
func (r attachmentRules) given(p string) bool {
	if hasUnsafeAttachmentPath(p) {
		return false
	}
	clean := r.resolve(p)
	return !hasUnsafeAttachmentPath(clean) && (r.saved(clean) || r.saidPath(p, clean))
}

// mentioned: p written in a text is taken as an attachment by itself only where the user's own files land, never any
// path the user named (a file of a repository there would be copied instead of edited where it is).
func (r attachmentRules) mentioned(p string) bool {
	if hasUnsafeAttachmentPath(p) {
		return false
	}
	clean := r.resolve(p)
	return !hasUnsafeAttachmentPath(clean) &&
		(r.saved(clean) || appUploadName.MatchString(path.Base(attachmentPathSlashes(clean))) && r.saidPath(p, clean))
}

// Check resolves the named attachments and refuses one the user did not give, so the tool cannot move any
// file between computers.
func (c *Component) Check(ctx context.Context, from, self string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	r := c.attachmentRules(ctx, from, self)
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !r.given(p) {
			return nil, fmt.Errorf("attachment %s is not one the user gave you in this conversation: only a picture or file they sent, or a path they wrote, can be handed to an agent", p)
		}
		out = append(out, r.resolve(p))
	}
	return out, nil
}

// Mentioned are the user's attachments a text names by path that are not among named already.
func (c *Component) Mentioned(ctx context.Context, from, self, text string, named []string) []string {
	var out []string
	var r *attachmentRules
	seen := map[string]bool{}
	for _, p := range named {
		seen[p] = true
	}
	for _, m := range textPath.FindAllStringSubmatch(text, -1) {
		p := strings.TrimRight(m[1], ".:")
		if seen[p] || len(out) >= attachmentsMost {
			continue
		}
		seen[p] = true
		if r == nil {
			rr := c.attachmentRules(ctx, from, self)
			r = &rr
		}
		if r.mentioned(p) {
			out = append(out, p)
		}
	}
	return out
}

// userSaid is the text of the user's messages in conversation self on machine (its recent turns): where the paths of
// the files they sent are.
func (c *Component) userSaid(ctx context.Context, machine, self string) string {
	if machine == "" || self == "" {
		return ""
	}
	var res struct {
		Items []proto.Item `json:"items"`
	}
	if err := c.host.Call(ctx, machine, assistantwire.DeviceSessionItems, map[string]any{"session_id": self, "turns": 40, "lazy_images": true}, &res); err != nil {
		c.host.Logf("attachments: read %s on %s: %v", self, machine, err)
		return ""
	}
	var b strings.Builder
	for _, it := range res.Items {
		if it.Role == "user" && it.Text != "" {
			b.WriteString(it.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Handed are the attachments as they reach the agent's computer.
type Handed struct {
	Files, Pictures []string          // their paths there
	Missing         []string          // named ones that could not come, with why
	Copied          bool              // copied there from the assistant's computer
	moved           map[string]string // a path on the assistant's computer → its copy's, for the text
}

// Hand gets the named paths and those a text mentioned from the assistant's computer (from) to the agent's
// (to): the same paths on the same computer, copies on another. A mentioned one that cannot be copied (a directory,
// one too big) is left as the text has it, unlisted.
func (c *Component) Hand(ctx context.Context, from, to string, named, mentioned []string) Handed {
	var h Handed
	same := from == "" || from == to || c.host.SameMachine(from, to)
	if same {
		for _, p := range named {
			h.add(p, isPicturePath(p))
		}
		return h
	}
	h.Copied = true
	for i, p := range append(append([]string(nil), named...), mentioned...) {
		source := p
		if proto.WindowsPath(p) {
			source = proto.NodeClean(p)
		} else if strings.HasPrefix(p, `~\`) {
			source = "~/" + p[2:]
		}
		if at, ok := h.moved[source]; ok {
			h.moved[p] = at
			continue
		}
		at, picture, err := c.copyAttachment(ctx, from, to, source)
		if err != nil {
			if i < len(named) {
				h.Missing = append(h.Missing, i18n.T(c.host.Lang(ctx), "assistant-attachments.missing_detail", i18n.Args{"path": p, "error": err.Error()}))
			}
			continue
		}
		if h.moved == nil {
			h.moved = map[string]string{}
		}
		h.moved[source], h.moved[p] = at, at
		h.add(at, picture)
	}
	return h
}

func (h *Handed) add(p string, picture bool) {
	if picture {
		h.Pictures = append(h.Pictures, p)
	} else {
		h.Files = append(h.Files, p)
	}
}

// copyAttachment copies p from one computer into the other's uploads/terminal and says where it is and whether it is a
// picture.
func (c *Component) copyAttachment(ctx context.Context, from, to, p string) (string, bool, error) {
	name, mime, data, err := c.Read(ctx, from, p)
	if err != nil {
		return "", false, err
	}
	at, err := c.host.UploadBytesInto(ctx, to, name, data, "terminal")
	if err != nil {
		return "", false, err
	}
	return at, strings.HasPrefix(mime, "image/") || isPicturePath(p), nil
}

// Text is what ends the agent's message: the files, what is missing and the pictures (prompts/assistant/task_attachments).
func (h Handed) Text() string {
	if len(h.Files)+len(h.Missing)+len(h.Pictures) == 0 {
		return ""
	}
	return prompts.RenderTaskAttachments(prompts.TaskAttachments{Files: h.Files, Missing: h.Missing, Pictures: h.Pictures, Copied: h.Copied})
}

// Said is what the tool's answer adds: how many went and which did not.
func (h Handed) Said() string {
	n := len(h.Files) + len(h.Pictures)
	if n == 0 && len(h.Missing) == 0 {
		return ""
	}
	out := fmt.Sprintf(" Attachments: %d handed", n)
	if h.Copied && n > 0 {
		out += " (copied to the agent's computer; the text names the copies)"
	}
	if len(h.Missing) > 0 {
		out += "; not handed: " + strings.Join(h.Missing, "; ")
	}
	return out + "."
}

// With is text with each copied path named by its copy, ended by the attachments' part.
func With(text string, h Handed) string {
	text = replaceAttachmentPaths(text, h.moved)
	if a := h.Text(); a != "" {
		return text + "\n\n" + a
	}
	return text
}

func replaceAttachmentPaths(text string, moved map[string]string) string {
	if len(moved) == 0 || text == "" {
		return text
	}
	keys := make([]string, 0, len(moved))
	for k := range moved {
		if k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return text
	}
	slices.SortFunc(keys, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		leftOK := i == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(text[:i])
			leftOK = isPathLeftBoundary(r)
		}
		matched := false
		if leftOK {
			for _, k := range keys {
				if strings.HasPrefix(text[i:], k) && isPathRightBoundary(text[i+len(k):]) {
					out.WriteString(moved[k])
					i += len(k)
					matched = true
					break
				}
			}
		}
		if !matched {
			_, size := utf8.DecodeRuneInString(text[i:])
			out.WriteString(text[i : i+size])
			i += size
		}
	}
	return out.String()
}

// SanitizeName is raw's last path element (after a / or a \) as a file name: invalid UTF-8 and control characters
// dropped and spaces trimmed, or "" when what is left is empty, "/" or only dots.
func SanitizeName(raw string) string {
	base := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	base = strings.ToValidUTF8(base, "")
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, base)
	base = strings.TrimSpace(base)
	if base == "" || base == "/" || strings.Trim(base, ".") == "" {
		return ""
	}
	return base
}

// Read reads a file on machine whole, in file.chunk's pieces (as the hub's downloads read one), refusing one
// over attachmentMostBytes before any of it is read.
func (s *Component) Read(ctx context.Context, machine, p string) (name, mime string, data []byte, err error) {
	var head proto.FileChunk
	if err := s.host.Call(ctx, machine, "file.chunk", proto.FileChunkRequest{Path: p}, &head); err != nil {
		return "", "", nil, err
	}
	if head.Size < 0 {
		return "", "", nil, fmt.Errorf("invalid file size")
	}
	if head.Size > attachmentMostBytes {
		return "", "", nil, fmt.Errorf("over %d MB", attachmentMostBytes>>20)
	}
	data = make([]byte, 0, min(head.Size, int64(proto.FileDownloadChunkBytes)))
	for int64(len(data)) < head.Size {
		var c proto.FileChunk
		remaining := head.Size - int64(len(data))
		req := proto.FileChunkRequest{
			Path:     p,
			Offset:   int64(len(data)),
			Length:   int(min(int64(proto.FileDownloadChunkBytes), remaining)),
			Revision: head.Revision,
		}
		if err := s.host.Call(ctx, machine, "file.chunk", req, &c); err != nil {
			return "", "", nil, err
		}
		if len(c.Data) == 0 {
			return "", "", nil, fmt.Errorf("the file ended early")
		}
		if int64(len(c.Data)) > attachmentMostBytes-int64(len(data)) || int64(len(c.Data)) > remaining {
			return "", "", nil, fmt.Errorf("file size exceeded declared limit")
		}
		data = append(data, c.Data...)
	}
	name = SanitizeName(head.Name)
	if name == "" {
		name = SanitizeName(p)
	}
	if name == "" {
		name = "file"
	}
	return name, head.Mime, data, nil
}

// isPicturePath: the file's extension is a picture's (as the node saves them, node/send.go).
func isPicturePath(p string) bool {
	switch strings.ToLower(path.Ext(attachmentPathSlashes(p))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic":
		return true
	}
	return false
}
