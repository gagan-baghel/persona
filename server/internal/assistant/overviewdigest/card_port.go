package overviewdigest

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CardSettings is the one settings read needed by the Feishu chart kill switch.
type CardSettings interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
}

// CardPort is the constructor-built read-only port promoted through the root's
// thin Lark/briefing adapters. It carries no writes and adds no root methods.
type CardPort struct {
	source   Source
	settings func() CardSettings
}

// NewCardPort binds the server digest source and current manager settings reader.
func NewCardPort(source Source, settings func() CardSettings) CardPort {
	return CardPort{source: source, settings: settings}
}

// OverviewDigest reads the server-owned ranked projection.
func (p CardPort) OverviewDigest(ctx context.Context, axis string, limit int) (assistantwire.OverviewDigest, error) {
	return Read(ctx, p.source, axis, limit)
}

// FeishuCardChartsEnabled reports the native-chart kill switch. Missing,
// unreadable or non-boolean settings fail open; table/text fallbacks stay on.
func (p CardPort) FeishuCardChartsEnabled(ctx context.Context) bool {
	if p.settings == nil {
		return true
	}
	settings := p.settings()
	if settings == nil {
		return true
	}
	var on bool
	ok, err := settings.Setting(ctx, assistantwire.FeishuCardChartsSetting, &on)
	return err != nil || !ok || on
}
