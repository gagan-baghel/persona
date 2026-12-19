package outboundtext

// NormalizeMentionUserID lets the black-box mention tests check the identifier rule; production code calls
// classifyOutboundMentionUserID directly, so the package does not export it.
var NormalizeMentionUserID = normalizeMentionUserID
