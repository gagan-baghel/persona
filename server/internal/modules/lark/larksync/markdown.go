package larksync

import "github.com/nwverse/persona/server/extensions/lark/syncalgo"

type docxBlock = syncalgo.DocxBlock

const truncatedMark = syncalgo.TruncatedMark

func renderDocx(docID string, blocks []docxBlock) string { return syncalgo.RenderDocx(docID, blocks) }

func markdownTable(rows [][]any) string { return syncalgo.MarkdownTable(rows) }

func recordsTable(rows []map[string]any) string { return syncalgo.RecordsTable(rows) }

func bound(s string, n int) string { return syncalgo.Bound(s, n) }
