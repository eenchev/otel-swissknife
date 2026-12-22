// Package basicauth checks HTTP basic auth against a list of users. The UI
// (internal/auth) and the MCP server use it.
package basicauth

import (
	"crypto/subtle"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// User has a plain password or a bcrypt hash.
type User struct {
	Name, Password, Hash string
}

// Checker checks the users. It stops password guessing: see limiter.
type Checker struct {
	users []User
	limit limiter
	// Now is the clock, for tests.
	Now func() time.Time
	// dummyHash is checked when no user has the name, so a wrong name
	// takes as long as a wrong password (no user name discovery).
	dummyHash []byte
}

// New makes a checker.
func New(users []User) (*Checker, error) {
	c := &Checker{users: users, Now: time.Now}
	for _, u := range users {
		cost, err := bcrypt.Cost([]byte(u.Hash))
		if u.Hash == "" || err != nil {
			continue
		}
		c.dummyHash, err = bcrypt.GenerateFromPassword([]byte("no user has this name"), cost)
		return c, err
	}
	return c, nil
}

// Check gives the user name of the basic auth header, or ok false. wait is
// more than 0 when the client has too many failed sign-ins: then the
// password is not checked.
func (c *Checker) Check(r *http.Request) (name string, ok bool, wait time.Duration) {
	name, pass, has := r.BasicAuth()
	if !has {
		return "", false, 0
	}
	addr, now := clientAddr(r), c.Now()
	if wait := c.limit.blocked(addr, now); wait > 0 {
		return "", false, wait
	}
	if c.valid(name, pass) {
		return name, true, 0
	}
	c.limit.fail(addr, now)
	return "", false, 0
}

func (c *Checker) valid(name, pass string) bool {
	for _, u := range c.users {
		if subtle.ConstantTimeCompare([]byte(u.Name), []byte(name)) != 1 {
			continue
		}
		if u.Hash != "" {
			return bcrypt.CompareHashAndPassword([]byte(u.Hash), []byte(pass)) == nil
		}
		return subtle.ConstantTimeCompare([]byte(u.Password), []byte(pass)) == 1
	}
	if c.dummyHash != nil {
		_ = bcrypt.CompareHashAndPassword(c.dummyHash, []byte(pass))
	}
	return false
}
