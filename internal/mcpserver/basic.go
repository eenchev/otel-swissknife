package mcpserver

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/eenchev/otel-swissknife/internal/basicauth"
)

// BasicAuth lists the users for HTTP basic auth.
type BasicAuth struct {
	Users []BasicUser `yaml:"users"`
}

// BasicUser has a password (use ${file:} or ${env:}) or a bcrypt hash, and
// a role.
type BasicUser struct {
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	PasswordHash string `yaml:"password_hash"`
	Role         Role   `yaml:"role"`
}

func (b *BasicAuth) validate() error {
	if b == nil {
		return nil
	}
	if len(b.Users) == 0 {
		return errors.New("auth.basic needs users")
	}
	seen := map[string]bool{}
	for _, u := range b.Users {
		where := fmt.Sprintf("auth.basic user %q", u.Username)
		if u.Username == "" || strings.Contains(u.Username, ":") || seen[u.Username] {
			return errors.New(where + ": want a different name for each user, without a colon")
		}
		seen[u.Username] = true
		if (u.Password == "") == (u.PasswordHash == "") {
			return errors.New(where + " needs one of password or password_hash")
		}
		if u.PasswordHash != "" {
			if _, err := bcrypt.Cost([]byte(u.PasswordHash)); err != nil {
				return fmt.Errorf("%s: password_hash is not a bcrypt hash: %w", where, err)
			}
		}
		if err := u.Role.validate(where); err != nil {
			return err
		}
	}
	return nil
}

func (b *BasicAuth) checker() (*basicauth.Checker, error) {
	if b == nil {
		return nil, nil //nolint:nilnil // no basic auth
	}
	users := make([]basicauth.User, len(b.Users))
	for i, u := range b.Users {
		users[i] = basicauth.User{Name: u.Username, Password: u.Password, Hash: u.PasswordHash}
	}
	return basicauth.New(users)
}

func (b *BasicAuth) role(name string) Role {
	for _, u := range b.Users {
		if u.Username == name {
			return u.Role
		}
	}
	return ""
}
