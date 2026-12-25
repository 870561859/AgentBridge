package bridge

import (
	"context"
	"crypto/rand"
	"io"
	"slices"
	"sync"
	"testing"
)

// Capture only event types. The callback can run on several SSH goroutines.
func captureEvents(opts *Options) func() []Event {
	var mu sync.Mutex
	var seen []Event
	opts.OnEvent = func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, e)
	}
	return func() []Event {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func TestActivityWithoutLogging(t *testing.T) {
	for _, cmd := range []string{"status", "powershell"} {
		t.Run(cmd, func(t *testing.T) {
			opts := testOptions(t)
			events := captureEvents(&opts)
			input := ""
			if cmd == "powershell" {
				input = "Get-Date"
				opts.Run = func(context.Context, []byte, io.Writer, io.Writer, func(string)) error {
					if !slices.Equal(events(), []Event{Connected, Activity}) {
						t.Error("activity must be signalled before execution")
					}
					return nil
				}
			}
			s, err := Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			stop := sync.OnceFunc(s.Close)
			defer stop()
			if cmd == "status" {
				if c, err := client(s, rand.Text(), opts.Host.PublicKey()); err == nil {
					c.Close()
					t.Fatal("unexpected authentication")
				}
				if len(events()) != 0 {
					t.Fatal("unauthenticated connection generated events")
				}
			}
			run(t, s, cmd, input, true)
			stop()
			if got := events(); !slices.Equal(got, []Event{Connected, Activity, Disconnected}) {
				t.Fatalf("events %v", got)
			}
			if len(opts.Log.Entries()) != 0 {
				t.Fatal("activity must not enable logs")
			}
		})
	}
}

func TestStopDisconnectsAuthenticatedClients(t *testing.T) {
	opts := testOptions(t)
	events := captureEvents(&opts)
	s, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(s.Close)
	defer stop()
	for range 2 {
		c, err := client(s, opts.Password, opts.Host.PublicKey())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		// An accepted channel proves the server completed authentication.
		if _, err := c.NewSession(); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	if got := events(); !slices.Equal(got, []Event{Connected, Connected, Disconnected, Disconnected}) {
		t.Fatalf("events %v", got)
	}
}
