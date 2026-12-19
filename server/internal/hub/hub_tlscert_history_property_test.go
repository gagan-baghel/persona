package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
)

func TestTLSCertHistory(t *testing.T) {
	t.Run("HUB-TLSCERT-PIN-COMPAT", func(t *testing.T) { // #6306 c4e0891f, #631 8b84dbc5
		rng := rand.New(rand.NewPCG(0x1a210df2245aa2c8, 1))
		now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		for iteration := range 5 {
			dir := t.TempDir()
			legacy := []string{compat.LegacyHubDNS("unit")}
			pins := make([]string, 3)
			var creators sync.WaitGroup
			for i := range pins {
				creators.Go(func() {
					_, pin, err := loadOrCreateTLS(dir, legacy, now)
					if err != nil {
						t.Error(err)
					}
					pins[i] = pin
				})
			}
			creators.Wait()
			keyFile := filepath.Join(dir, "hub.key")
			key, err := os.ReadFile(keyFile)
			if err != nil {
				t.Fatal(err)
			}
			names := []string{"unit.persona.invalid"}
			crt, pin, err := loadOrCreateTLS(dir, names, now)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(crt.Leaf.RawSubjectPublicKeyInfo)
			for _, initial := range pins {
				if initial != pin || initial != base64.RawURLEncoding.EncodeToString(digest[:]) {
					t.Fatal("identity changed across concurrent creation or rename")
				}
			}
			delta := []time.Duration{-1, 0, 1, time.Duration(rng.IntN(86_400)) * time.Second}[iteration%4]
			at := crt.Leaf.NotAfter.Add(-30*24*time.Hour + delta)
			next, nextPin, err := loadOrCreateTLS(dir, names, at)
			if err != nil || nextPin != pin || bytes.Equal(crt.Certificate[0], next.Certificate[0]) != (delta < 0) {
				t.Fatalf("renewal at threshold %+v: %v", delta, err)
			}
			if got, err := os.ReadFile(keyFile); err != nil || !bytes.Equal(key, got) {
				t.Fatal("renewal replaced identity bytes")
			}
			broken := key[:1+rng.IntN(20)]
			if err := os.WriteFile(keyFile, broken, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := loadOrCreateTLS(dir, names, at); err == nil {
				t.Fatal("invalid existing key was accepted")
			}
			if got, err := os.ReadFile(keyFile); err != nil || !bytes.Equal(got, broken) {
				t.Fatal("invalid identity was overwritten")
			}
		}
	})
}
