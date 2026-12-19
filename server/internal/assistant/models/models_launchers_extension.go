package models

// The shape an extension's launchers.read token reads of one launcher (extwire/launchers_scopes.go): a redacted
// selector view for a picker. A dedicated type, not a filtered map, keeps any field LauncherView grows later out of
// the extension's answer until it is copied here on purpose.
type extensionLauncherView struct {
	Name        string                   `json:"name"`
	DisplayName string                   `json:"display_name,omitempty"`
	Kind        string                   `json:"kind,omitempty"`
	Agent       string                   `json:"agent,omitempty"`
	Model       string                   `json:"model,omitempty"`
	SmallModel  string                   `json:"small_model,omitempty"`
	Effort      string                   `json:"effort,omitempty"`
	Models      []extensionProviderModel `json:"models,omitempty"`
	HasKey      bool                     `json:"has_key,omitempty"`
	Hidden      bool                     `json:"hidden,omitempty"`
	Pi          bool                     `json:"pi,omitempty"`
}

// extensionProviderModel is the part of a provider model an extension may see: its id and name, never its price,
// limits or where it is inherited from.
type extensionProviderModel struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// launchersForExtension redacts the launcher list to the selector view: names and models for a picker, nothing of
// the machines, gateways, proxies, keys or shell configuration behind them.
func launchersForExtension(views []LauncherView) []extensionLauncherView {
	out := make([]extensionLauncherView, 0, len(views))
	for _, v := range views {
		ev := extensionLauncherView{
			Name:        v.Name,
			DisplayName: v.DisplayName,
			Kind:        v.Kind,
			Agent:       v.Agent,
			Model:       v.Model,
			SmallModel:  v.SmallModel,
			Effort:      v.Effort,
			HasKey:      v.HasKey,
			Hidden:      v.Hidden,
			Pi:          v.Pi,
		}
		for _, m := range v.Models {
			ev.Models = append(ev.Models, extensionProviderModel{ID: m.ID, Name: m.Name})
		}
		out = append(out, ev)
	}
	return out
}
