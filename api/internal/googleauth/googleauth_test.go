package googleauth_test

import (
	"testing"

	"github.com/oneaccord/restro/api/internal/googleauth"
)

func TestDisabledWithoutClientID(t *testing.T) {
	if googleauth.New("") != nil {
		t.Fatal("no client id must mean no verifier")
	}
	if googleauth.New("abc.apps.googleusercontent.com") == nil {
		t.Fatal("client id set must give a verifier")
	}
}
