package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/claudeplugin"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func doctorClaudePlugin(ctx context.Context, lang i18n.Lang, fix bool) (DoctorCheck, bool, bool) {
	if !fix {
		if st := cachedClaudePluginStatus(); st != nil {
			return formatClaudePluginCheck(lang, *st, nil, false)
		}
	}
	return checkClaudePlugin(ctx, lang, fix, ClaudePluginManager(nil).Do)
}

func doctorClaudePluginReadOnly(_ context.Context, lang i18n.Lang, _ bool) (DoctorCheck, bool, bool) {
	st := cachedClaudePluginStatus()
	if st == nil {
		return DoctorCheck{}, false, false
	}
	return formatClaudePluginCheck(lang, *st, nil, false)
}

func cachedClaudePluginStatus() *proto.ClaudePlugin {
	if k := claudePluginKeeper.Load(); k != nil {
		if st := k.Status(); st != nil {
			return st
		}
	}
	if st, err := claudeplugin.ReadStatus(ClaudePluginManager(nil).DataDir); err == nil && st != nil {
		return st
	}
	return nil
}

func checkClaudePlugin(ctx context.Context, lang i18n.Lang, fix bool,
	do func(context.Context, claudeplugin.Op) (proto.ClaudePlugin, error)) (DoctorCheck, bool, bool) {
	st, err := do(ctx, claudeplugin.OpStatus)
	if err == nil && st.State == proto.ClaudePluginClaudeMissing {
		return DoctorCheck{}, false, false
	}
	current := err == nil && st.State == proto.ClaudePluginInstalled && st.Bundled != "" && st.Version == st.Bundled
	fixed := fix && !current
	if fixed {
		st, err = do(ctx, claudeplugin.OpInstall)
	}
	return formatClaudePluginCheck(lang, st, err, fixed)
}

func formatClaudePluginCheck(lang i18n.Lang, st proto.ClaudePlugin, err error, fixed bool) (DoctorCheck, bool, bool) {
	if err == nil && st.State == proto.ClaudePluginClaudeMissing {
		return DoctorCheck{}, false, false
	}
	current := err == nil && st.State == proto.ClaudePluginInstalled && st.Bundled != "" && st.Version == st.Bundled
	c := DoctorCheck{Name: "claude-plugin", Status: DoctorWarn,
		Detail: i18n.T(lang, "node-doctor.claude_plugin_warn"), Hint: i18n.T(lang, "node-doctor.claude_plugin_hint")}
	if current {
		c.Status, c.Hint = DoctorOK, ""
		c.Detail = i18n.T(lang, "node-doctor.claude_plugin_ok", i18n.Args{"version": st.Version})
	} else {
		c.Items = []string{st.State}
		if err != nil {
			c.Items = append(c.Items, err.Error())
		} else if st.Error != "" {
			c.Items = append(c.Items, st.Error)
		}
	}
	return c, true, fixed && current
}
