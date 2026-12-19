package proto

// FeatureURLSign advertises POST /api/v1/auth/url-sign: short-lived single-resource signed URLs (?sig=...) and the
// WebSocket subprotocol auth (#27877; docs/protocol/protocol.md). A client that sees it signs the media and file URLs
// a browser element loads; with an older hub that lacks it, the web fetches them with `Authorization: Bearer` into a
// local blob URL instead, so the long-lived token stays out of URLs either way.
const FeatureURLSign = "url_sign"

func init() { Features = append(Features, FeatureURLSign) }
