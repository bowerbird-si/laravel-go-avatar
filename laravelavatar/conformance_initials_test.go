package laravelavatar

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-avatar"
)

type initialsFixtureInput struct {
	Name      string `json:"name"`
	Length    int    `json:"length"`
	Uppercase bool   `json:"uppercase"`
	ASCII     bool   `json:"ascii"`
	RTL       bool   `json:"rtl"`
}

func TestWithAvatarInitialsFixtures(t *testing.T) {
	raw, err := os.ReadFile("../testdata/conformance/initials.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			ID       string
			Input    initialsFixtureInput
			Expected struct {
				Status string
				Value  json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"initials-single-word-chars-1", "initials-custom-generator-args"} {
		t.Run(id, func(t *testing.T) {
			for _, c := range fixture.Cases {
				if c.ID != id {
					continue
				}
				if c.Expected.Status != "ok" {
					t.Fatalf("unexpected fixture status: %s", c.Expected.Status)
				}
				in := c.Input
				opts := []avatar.Option{avatar.Chars(in.Length), avatar.Uppercase(in.Uppercase), avatar.ASCII(in.ASCII), avatar.RTL(in.RTL)}
				if id == "initials-single-word-chars-1" {
					var want string
					if err := json.Unmarshal(c.Expected.Value, &want); err != nil {
						t.Fatal(err)
					}
					ctx, _ := testApp(t, WithAvatar(opts...))
					a, err := From(ctx).Create(in.Name)
					if err != nil || a.Initials() != want {
						t.Errorf("WithAvatar(Chars(%d)): %q, %v, PHP %q", in.Length, a.Initials(), err, want)
					}
					return
				}
				var want struct {
					Initials    string
					Captured    initialsFixtureInput `json:"captured_args"`
					SVGContains bool                 `json:"svg_contains_cust"`
				}
				if err := json.Unmarshal(c.Expected.Value, &want); err != nil {
					t.Fatal(err)
				}
				var captured initialsFixtureInput
				opts = append(opts, avatar.Generator(avatar.InitialsFunc(func(name string, o avatar.InitialsOptions) string {
					captured = initialsFixtureInput{name, o.Length, o.Uppercase, o.ASCII, o.RTL}
					return "CUST"
				})))
				ctx, _ := testApp(t, WithAvatar(opts...))
				a, err := From(ctx).Create(in.Name)
				if err != nil {
					t.Fatal(err)
				}
				if a.Initials() != want.Initials || captured != want.Captured ||
					strings.Contains(a.SVG(), ">CUST</text>") != want.SVGContains {
					t.Errorf("custom generator = %q, args %+v, PHP %q with %+v", a.Initials(), captured, want.Initials, want.Captured)
				}
				return
			}
			t.Fatalf("fixture %q is missing", id)
		})
	}
}
