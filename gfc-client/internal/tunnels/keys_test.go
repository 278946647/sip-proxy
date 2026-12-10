package tunnels

import "testing"

func TestGenerateKeypairRoundTrip(t *testing.T) {
	kp, err := GenerateKeypair()
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	pub, err := PublicKeyFromPrivate(kp.PrivateKey)
	if err != nil {
		t.Fatalf("PublicKeyFromPrivate: %v", err)
	}
	if pub != kp.PublicKey {
		t.Fatalf("public key mismatch: got %s want %s", pub, kp.PublicKey)
	}
	if Fingerprint(kp.PublicKey) == "" {
		t.Fatal("fingerprint should not be empty")
	}
	if _, err := PublicKeyFromPrivate("not-base64"); err == nil {
		t.Fatal("invalid private key should fail")
	}
}
