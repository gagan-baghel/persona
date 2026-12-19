package inboxtranslate

import "github.com/nwverse/persona/server/internal/assistant/translatesegment"

const (
	segHeading   = translatesegment.Heading
	segParagraph = translatesegment.Paragraph
	segItem      = translatesegment.Item
	segQuote     = translatesegment.Quote
	segCell      = translatesegment.Cell
)

type segBlock struct {
	id, kind, prefix, source, cont, masked string
	spans                                  []string
}

type segReply struct {
	blocks []segBlock
	suffix string
}

func segmentReply(text, target string) segReply {
	r := translatesegment.SegmentReply(text, target)
	out := segReply{blocks: make([]segBlock, 0, len(r.Blocks())), suffix: r.Suffix()}
	for _, b := range r.Blocks() {
		out.blocks = append(out.blocks, segBlock{
			id: b.ID(), kind: b.Kind(), prefix: b.Prefix(), source: b.Source(), cont: b.Cont(),
			masked: b.Masked(), spans: b.Spans(),
		})
	}
	return out
}

func segRestore(masked string, spans []string) string {
	return translatesegment.Restore(masked, spans)
}

func segFinish(b segBlock, translated string) string {
	return translatesegment.Finish(b.kind, b.masked, b.spans, translated)
}

func segSame(b segBlock, finished string) bool {
	return translatesegment.Same(b.masked, finished)
}

type segRestorer struct {
	spans []string
	r     *translatesegment.Restorer
}

func (r *segRestorer) add(piece string) string {
	if r.r == nil {
		r.r = translatesegment.NewRestorer(r.spans)
	}
	return r.r.Add(piece)
}
