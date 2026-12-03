// Package release upgrades this program to a newer release (R84): it finds and downloads the
// release for this system, checks it exactly as setup.sh does (the SSH signature of SHA256SUMS
// by the release key, then the program's checksum), runs it to read its version, and puts it
// in place of the running program, keeping the previous one next to it. The signature is
// checked in Go, so every system (Windows too) follows the same steps without ssh-keygen.
package release

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Verify checks an armored SSH signature (`ssh-keygen -Y sign -n namespace`, the SSHSIG
// format) of msg against one allowed-signers line ("principal [options] keytype base64
// [comment]"), as `ssh-keygen -Y verify -I principal -n namespace` does. The signer line's
// namespaces= option, when present, must name namespace.
func Verify(signer, principal, namespace string, msg, armored []byte) error {
	pub, err := parseSigner(signer, principal, namespace)
	if err != nil {
		return err
	}
	blob, err := unarmor(armored)
	if err != nil {
		return err
	}
	magic := []byte("SSHSIG")
	if !bytes.HasPrefix(blob, magic) {
		return errors.New("the signature is not an SSH signature")
	}
	var sig struct {
		Version   uint32
		PublicKey []byte
		Namespace string
		Reserved  []byte
		HashAlg   string
		Signature []byte
	}
	if err := ssh.Unmarshal(blob[len(magic):], &sig); err != nil {
		return fmt.Errorf("the signature cannot be read: %w", err)
	}
	if sig.Version != 1 {
		return fmt.Errorf("the signature has version %d (1 expected)", sig.Version)
	}
	if sig.Namespace != namespace {
		return fmt.Errorf("the signature is for %q, not %q", sig.Namespace, namespace)
	}
	if !bytes.Equal(sig.PublicKey, pub.Marshal()) {
		return errors.New("the signature is not by the release key")
	}
	var h []byte
	switch sig.HashAlg {
	case "sha512":
		s := sha512.Sum512(msg)
		h = s[:]
	case "sha256":
		s := sha256.Sum256(msg)
		h = s[:]
	default:
		return fmt.Errorf("the signature uses the unknown hash %q", sig.HashAlg)
	}
	signed := append(append([]byte{}, magic...), ssh.Marshal(struct {
		Namespace string
		Reserved  []byte
		HashAlg   string
		Hash      []byte
	}{namespace, nil, sig.HashAlg, h})...) // OpenSSH signs an empty reserved field
	var s ssh.Signature
	if err := ssh.Unmarshal(sig.Signature, &s); err != nil {
		return fmt.Errorf("the signature cannot be read: %w", err)
	}
	if s.Format == ssh.KeyAlgoRSA { // RSA with SHA-1, which ssh-keygen -Y verify refuses too
		return errors.New("the signature uses RSA with SHA-1, which is not accepted")
	}
	if err := pub.Verify(signed, &s); err != nil {
		return errors.New("the signature does not match")
	}
	return nil
}

// parseSigner reads an allowed-signers line for principal and namespace.
func parseSigner(line, principal, namespace string) (ssh.PublicKey, error) {
	line = strings.TrimSpace(line)
	name, rest, ok := strings.Cut(line, " ")
	if !ok || name != principal {
		return nil, fmt.Errorf("the release key line is not for %q", principal)
	}
	pub, _, opts, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(rest)))
	if err != nil {
		return nil, fmt.Errorf("the release key line cannot be read: %w", err)
	}
	for _, o := range opts {
		v, ok := strings.CutPrefix(o, "namespaces=")
		if !ok {
			continue
		}
		if !slices.Contains(strings.Split(strings.Trim(v, `"`), ","), namespace) {
			return nil, fmt.Errorf("the release key may not sign %q", namespace)
		}
	}
	return pub, nil
}

// unarmor decodes "-----BEGIN SSH SIGNATURE----- … -----END SSH SIGNATURE-----".
func unarmor(b []byte) ([]byte, error) {
	const begin, end = "-----BEGIN SSH SIGNATURE-----", "-----END SSH SIGNATURE-----"
	s := strings.TrimSpace(string(b))
	body, ok := strings.CutPrefix(s, begin)
	if !ok {
		return nil, errors.New("the signature is not an armored SSH signature")
	}
	body, ok = strings.CutSuffix(body, end)
	if !ok {
		return nil, errors.New("the signature is incomplete")
	}
	out, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(body), ""))
	if err != nil {
		return nil, fmt.Errorf("the signature cannot be decoded: %w", err)
	}
	return out, nil
}
