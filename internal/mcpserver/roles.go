package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Role tells which tools a client gets.
type Role string

// The roles. RoleWrite includes RoleRead.
const (
	RoleRead  Role = "read"  // only the tools that do not change the proxy
	RoleWrite Role = "write" // all tools
)

func (r Role) validate(where string) error {
	if r != RoleRead && r != RoleWrite {
		return fmt.Errorf("%s: role %q: want read or write", where, r)
	}
	return nil
}

// identity is a client that signed in: its name for the audit and the log,
// and its role.
type identity struct {
	name string
	role Role
}

type roleKey struct{}

func withRole(ctx context.Context, r Role) context.Context {
	return context.WithValue(ctx, roleKey{}, r)
}

// roleOf is the role of a request. A request that no check gave a role to
// can only read.
func roleOf(ctx context.Context) Role {
	if r, ok := ctx.Value(roleKey{}).(Role); ok {
		return r
	}
	return RoleRead
}

// onlyRead gives the tools of RoleRead.
func onlyRead(tools []tool) []tool {
	return slices.DeleteFunc(slices.Clone(tools), func(t tool) bool { return t.write })
}

// Token is a static bearer token. In the config, a text is a token with
// RoleWrite, and an object gives the role and a name for the audit.
type Token struct {
	Token string `yaml:"token"`
	Name  string `yaml:"name"`
	Role  Role   `yaml:"role"`
}

// UnmarshalYAML reads a text or an object. It refuses unknown keys, as the
// rest of the config does.
func (t *Token) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		t.Role = RoleWrite
		return n.Decode(&t.Token)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i].Value; !slices.Contains([]string{"token", "name", "role"}, k) {
			return fmt.Errorf("line %d: auth.tokens: unknown key %q", n.Content[i].Line, k)
		}
	}
	type plain Token
	return n.Decode((*plain)(t))
}

// OAuthRoles maps a claim of an access token to the roles.
type OAuthRoles struct {
	// Claim has the scopes, groups or roles of the client: a list or a
	// text with spaces. A dot goes into an object (realm_access.roles).
	// Empty: the scopes (scope or scp).
	Claim string `yaml:"claim"`
	// Read and Write are the values that give the role.
	Read  []string `yaml:"read"`
	Write []string `yaml:"write"`
}

func (r *OAuthRoles) validate() error {
	if len(r.Read)+len(r.Write) == 0 {
		return errors.New("auth.oauth.roles needs values in read or write")
	}
	if slices.Contains(slices.Concat(r.Read, r.Write), "") {
		return errors.New("auth.oauth.roles: a value in read or write is empty")
	}
	return nil
}

// role gives the role for the claims, or empty when no value gives one.
func (r *OAuthRoles) role(claims map[string]any) Role {
	have := scopesOf(claims)
	if r.Claim != "" {
		have = words(claim(claims, r.Claim))
	}
	has := func(v string) bool { return slices.Contains(have, v) }
	switch {
	case slices.ContainsFunc(r.Write, has):
		return RoleWrite
	case slices.ContainsFunc(r.Read, has):
		return RoleRead
	}
	return ""
}

func scopesOf(claims map[string]any) []string {
	return append(words(claims["scope"]), words(claims["scp"])...)
}

// claim finds a claim by its full name (it can be a URL with dots), or
// else goes into the objects at each dot.
func claim(claims map[string]any, name string) any {
	if v, ok := claims[name]; ok {
		return v
	}
	head, rest, ok := strings.Cut(name, ".")
	obj, isObj := claims[head].(map[string]any)
	if !ok || !isObj {
		return nil
	}
	return claim(obj, rest)
}

// words gives the texts of a claim: a list, or a text with spaces.
func words(v any) []string {
	switch x := v.(type) {
	case string:
		return strings.Fields(x)
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
