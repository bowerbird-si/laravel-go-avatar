package laravelavatar_test

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com"
	"go.laravel.com/laraveltest"
)

// Installing the package in a Laravel for Go application, and using the avatar
// it provides from a request, a job or a command.
func Example() {
	app, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Packages: []laravel.Package{laravelavatar.New()},
	})
	if err != nil {
		log.Fatal(err)
	}
	// In a handler, use r.Context(); in a job, listener or command, the ctx it received.
	ctx := app.Context(context.Background())

	base := laravelavatar.From(ctx)
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(a.Initials(), a.Width(), a.Height())

	// A PNG data URI for an <img src>, cached for a day.
	dataURI, err := laravelavatar.Base64(ctx, a)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.HasPrefix(dataURI, "data:image/png;base64,"))
	// Output:
	// JD 100 100
	// true
}
