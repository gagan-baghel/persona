package extension

import (
	"cmp"
	"slices"

	"github.com/nwverse/persona/server/internal/extwire"
)

type VerifiedProvenance struct{ kind extwire.WebBundleProvenance }

func OfficialSigned() VerifiedProvenance { return VerifiedProvenance{extwire.WebBundleOfficialSigned} }
func ThirdPartySigned() VerifiedProvenance {
	return VerifiedProvenance{extwire.WebBundleThirdPartySigned}
}
func Unsigned() VerifiedProvenance   { return VerifiedProvenance{extwire.WebBundleUnsigned} }
func KeyRemoved() VerifiedProvenance { return VerifiedProvenance{"key_removed"} }

func (source VerifiedProvenance) String() string { return cmp.Or(string(source.kind), "invalid") }

func (source VerifiedProvenance) Valid() bool { return source.kind.Valid() }

func verifiedSigner(spec, key string, trusted []string) VerifiedProvenance {
	if IsOfficialMarket(spec) {
		if key != "" && key == Official.SigningKey {
			return OfficialSigned()
		}
		return VerifiedProvenance{}
	}
	if key == "" && len(trusted) == 0 {
		return Unsigned()
	}
	if id := MarketKeyID(key); id == "" || officialKeyID(id) {
		return VerifiedProvenance{}
	}
	if !slices.Contains(trusted, key) {
		return KeyRemoved()
	}
	return ThirdPartySigned()
}

func (market MarketRecord) HasTrustedSignature() bool {
	if market.Signature.State != SigSigned || market.Signature.KeyID == "" {
		return false
	}
	if IsOfficialMarket(market.Spec) {
		return (market.SigningKey == "" || market.SigningKey == Official.SigningKey) && market.Signature.KeyID == MarketKeyID(Official.SigningKey)
	}
	return slices.ContainsFunc(market.TrustedKeys, func(key string) bool {
		return MarketKeyID(key) == market.Signature.KeyID && !officialKeyID(market.Signature.KeyID)
	})
}

func (market MarketRecord) packageProvenance(id, key string) VerifiedProvenance {
	if id == "" || market.ID != id || market.Spec == "" || market.Signature.Bad() {
		return VerifiedProvenance{}
	}
	source := verifiedSigner(market.Spec, key, market.TrustedKeys)
	if source == Unsigned() {
		if market.Signature.State == SigUnsigned || market.Signature.State == "" {
			return source
		}
		return VerifiedProvenance{}
	}
	if source.Valid() && !market.HasTrustedSignature() {
		return VerifiedProvenance{}
	}
	return source
}

func (entry *MarketEntry) VerifiedProvenance(market MarketRecord) VerifiedProvenance {
	if entry.verifiedKey != "" && entry.verifiedEntry != entryFingerprint(entry) {
		return VerifiedProvenance{}
	}
	return market.packageProvenance(market.ID, entry.verifiedKey)
}

func (record Record) VerifiedProvenance(market MarketRecord) VerifiedProvenance {
	id := FromMarket(record.Origin)
	if record.Source != SourceInstalled || id == "" {
		if record.MarketKey != "" {
			return VerifiedProvenance{}
		}
		return Unsigned()
	}
	if record.Origin != MarketOrigin(id, record.ID) || record.Remote != nil && !record.AttachedPackage() {
		return VerifiedProvenance{}
	}
	if record.MarketKey == "" && !market.Signature.Bad() && (market.ID == "" || market.ID == id) {
		return Unsigned()
	}
	return market.packageProvenance(id, record.MarketKey)
}

func (preview *Preview) VerifiedProvenance(market MarketRecord) VerifiedProvenance {
	if preview.source.Kind != "market" {
		return Unsigned()
	}
	if preview.Market != FromMarket(preview.source.String()) || preview.marketSpec != market.Spec ||
		preview.marketKey != TrustPin(market.Spec, market.SigningKey, market.TrustedKeys) {
		return VerifiedProvenance{}
	}
	return market.packageProvenance(preview.Market, preview.verifiedMarketKey)
}
