package auth

import (
	"context"
	"iter"
	"maps"
	"time"
)

type IdentityKey struct{}
type DisplayKey struct{}

func Owner(c context.Context) string { u, _ := c.Value(IdentityKey{}).(string); return u }

type Session struct {
	DisplayName string
	User        string
	Until       time.Time
}

var roles = map[string]string{"asha": "student", "dev": "student", "canteen": "canteen"}

func BuiltinUsers() iter.Seq[string] { return maps.Keys(roles) }
