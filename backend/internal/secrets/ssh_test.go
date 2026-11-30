package secrets

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSSHTarget(t *testing.T) {
	allowed := []string{"10.0.0.5", "github.com", "git:2222"}
	for in, want := range map[string]bool{
		"10.0.0.5": true, "10.0.0.5:22": true, "10.0.0.5:2222": false,
		"GitHub.com": true, "git:2222": true, "oc": false, "evil.example": false,
	} {
		if _, ok := sshTarget(in, allowed); ok != want {
			t.Errorf("%s: %v, want %v", in, ok, want)
		}
	}
}

func TestCheckPrivateKeyAndNormalize(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "")
	key := string(pem.EncodeToMemory(block))
	in, err := normalize(Input{Name: "deploy", Value: key, InjectKind: "ssh", InjectName: "deploy", AllowedHosts: []string{"10.0.0.5"}}, true)
	if err != nil || in.InjectFormat != "{secret}" {
		t.Fatalf("a valid SSH secret was refused: %v", err)
	}
	if _, err := normalize(Input{Name: "x", Value: "kein schluessel", InjectKind: "ssh", InjectName: "deploy", AllowedHosts: []string{"a"}}, true); err == nil || !strings.Contains(err.Error(), "not a private SSH key") {
		t.Errorf("garbage as key: %v", err)
	}
	enc, _ := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("geheim"))
	if _, err := normalize(Input{Name: "x", Value: string(pem.EncodeToMemory(enc)), InjectKind: "ssh", InjectName: "deploy", AllowedHosts: []string{"a"}}, true); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Errorf("a protected key: %v", err)
	}
	if _, err := normalize(Input{Name: "x", Value: key, InjectKind: "ssh", InjectName: "Root User", AllowedHosts: []string{"a"}}, true); err == nil {
		t.Error("a user with a space was accepted")
	}
	if _, err := normalize(Input{Name: "x", Value: "a\nb", InjectKind: "header", InjectName: "Authorization", AllowedHosts: []string{"a"}}, true); err == nil {
		t.Error("a multi-line value for an HTTP secret was accepted")
	}
}

func TestHostKeyFingerprint(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sp, _ := ssh.NewPublicKey(pub)
	authorized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	if got, want := hostKeyFingerprint(authorized), "ssh-ed25519 "+ssh.FingerprintSHA256(sp); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
