package domain

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The guest fixtures must round-trip through the types the gateway encodes,
// so a renamed or dropped field fails here before it reaches a client.
func TestGuestFixturesMatchModels(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/fixtures/guests.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Redeem struct {
			Response struct {
				Guest json.RawMessage `json:"guest"`
				User  json.RawMessage `json:"user"`
				Room  json.RawMessage `json:"room"`
			} `json:"response"`
		} `json:"redeem"`
		Member json.RawMessage `json:"member"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	roundTrip(t, "guest", fixture.Redeem.Response.Guest, &Guest{})
	roundTrip(t, "user", fixture.Redeem.Response.User, &User{})
	roundTrip(t, "room", fixture.Redeem.Response.Room, &Room{})
	roundTrip(t, "member", fixture.Member, &Member{})
}

func roundTrip(t *testing.T, name string, raw json.RawMessage, value any) {
	t.Helper()
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	_ = json.Unmarshal(raw, &want)
	_ = json.Unmarshal(encoded, &got)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("%s fixture does not match the model:\nfixture %v\nencoded %v", name, want, got)
	}
}
