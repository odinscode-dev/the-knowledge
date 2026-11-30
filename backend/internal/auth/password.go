package auth

import "crypto/rand"

// passwordAlphabet skips visually ambiguous characters (0/O, 1/l/I) — a
// generated password is read off a screen and handed over out of band (chat,
// in person), never emailed, so it needs to survive being retyped by a human.
const passwordAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz"

// generatedPasswordLength is comfortably above GoTrue's own minimum (6) —
// this is a generic reset value the person is forced to replace on their
// very next login, not a password meant to be kept.
const generatedPasswordLength = 16

// GeneratePassword creates a random password for an admin-triggered reset
// (internal/httpapi's usersResetPasswordHandler): shown once in that
// response, never stored in plaintext, and paired with must_change_password
// so it never outlives the person's next login. Rejection sampling keeps the
// alphabet uniform rather than letting byte%len bias toward the low end.
func GeneratePassword() (string, error) {
	out := make([]byte, 0, generatedPasswordLength)
	buf := make([]byte, generatedPasswordLength)
	limit := byte(256 - 256%len(passwordAlphabet))
	for len(out) < generatedPasswordLength {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b >= limit {
				continue
			}
			out = append(out, passwordAlphabet[int(b)%len(passwordAlphabet)])
			if len(out) == generatedPasswordLength {
				break
			}
		}
	}
	return string(out), nil
}
