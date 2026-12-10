package rooms

import (
	"crypto/sha256"

	"golang.org/x/crypto/bcrypt"
)

// HashPassword accepts the full byte length supported by legacy rooms.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	digest := sha256.Sum256([]byte(password))
	hash, err := bcrypt.GenerateFromPassword(digest[:], bcrypt.DefaultCost)
	return string(hash), err
}

func (r Room) MatchesPassword(password string) bool {
	if len(password) == 0 || len(password) > maxPasswordLength || !r.RequiresPassword {
		return false
	}
	digest := sha256.Sum256([]byte(password))
	return bcrypt.CompareHashAndPassword([]byte(r.PasswordHash), digest[:]) == nil
}
