package proto

import (
	"crypto/ecdh"
	"encoding/json"
	"errors"
)

// Secret fills in the browser (docs/extensions/secret-providers.md "Filling a page in the browser", #20352): values a
// provider resolved after the user approved the hand-off card, staged on the Mac's node as an Agent's hand-off is
// (secret.stage with Fill set, sealed with SealSecretFill), and filled into the page by the node itself
// (browser.call's secrets). The assistant's script never holds them.

// Limits on one browser call's fills, the same for the manager that asks and the node that fills.
const (
	SecretFillMost      = 8        // references in one call
	SecretFillValueMost = 16 << 10 // bytes in one value
)

// SecretKind is a referenced field's kind, as its provider says (secrets.describe's kind, wire.SecretFieldKind): which
// fields its value may go into.
type SecretKind string

// The kinds a fill knows; another is taken as SecretKindConcealed, the strictest.
const (
	SecretKindConcealed SecretKind = "concealed" // a password: a password field only
	SecretKindOTP       SecretKind = "otp"       // a one-time password's secret: the node fills the current code, never the secret
	SecretKindText      SecretKind = "text"      // other text (a user name, an email address)
)

// SecretFillPurpose is the kind of a fill's secrets.resolve purpose (its id the site's host, machine the Mac's).
const SecretFillPurpose = "fill"

// BrowserSecretFill is browser.call's secrets: the one-time ticket the values were staged under, the site the user
// approved (an exact HTTPS origin: the top document must be it), and the references in the order their values were
// staged, each with its kind. A node without nodeproto.BrowserSecretFill does not know it.
//
// FrameWebsites are the websites saved on each reference's item, in the order of Items, as the provider described
// them before the card (the lists the manager matched Site against). A field inside a frame of another origin is
// filled only when that frame's own origin is on every list, as Site is (extension.FillSiteMatches). Without them
// (an older manager), such a field is refused; an older node ignores them and refuses it too.
type BrowserSecretFill struct {
	Ticket        string              `json:"ticket"`
	Site          string              `json:"site"`
	Items         []BrowserSecretItem `json:"items"`
	FrameWebsites [][]string          `json:"frame_websites,omitempty"`
}

// ComputerSecretFill is computer.call's secrets, for run_steps only
// (docs/extensions/secret-providers.md "Filling an app"): the one-time ticket the values were staged under, the app
// the user approved (its bundle id: the batch's app must be it, and every step stays in it), and the references in
// the order their values were staged. A node without nodeproto.ComputerSecretFill does not know it.
type ComputerSecretFill struct {
	Ticket string              `json:"ticket"`
	App    AppBundleID         `json:"app"`
	Items  []BrowserSecretItem `json:"items"`
}

// AppBundleID is a Mac app's bundle identifier (com.example.app), as Cua Driver lists it.
type AppBundleID string

// BrowserSecretItem is one reference a browser or computer call may fill, never its value.
type BrowserSecretItem struct {
	Ref  string     `json:"ref"`
	Kind SecretKind `json:"kind"`
}

// secretFillInfo binds sealed fill values to this use and to the stage key's id: a sealed Agent hand-off does not open
// as fills, nor fills as a hand-off.
func secretFillInfo(keyID string) []byte { return []byte("persona secret fill v1\x00" + keyID) }

// SealSecretFill seals a browser call's values, in the order of its items, to the node's one-time key (key, keyID from
// a secret.stage check), as SealSecretEnv seals a hand-off (sealToStageKey). The JSON it encrypts is zeroed before it
// returns.
func SealSecretFill(key, keyID string, values [][]byte) ([]byte, error) {
	plain, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return sealToStageKey(key, secretFillInfo(keyID), plain)
}

// OpenSecretFill is SealSecretFill's inverse, on the node with the key's private half.
func OpenSecretFill(priv *ecdh.PrivateKey, keyID string, sealed []byte) ([][]byte, error) {
	plain, err := openFromStageKey(priv, secretFillInfo(keyID), sealed)
	if err != nil {
		return nil, errors.New("the fill values do not open with this key")
	}
	defer clear(plain)
	var values [][]byte
	if err := json.Unmarshal(plain, &values); err != nil {
		return nil, errors.New("the fill values do not read")
	}
	return values, nil
}
