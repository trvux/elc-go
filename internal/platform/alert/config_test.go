package alert

import (
	"context"
	"slices"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestChatIDsAreSplitOnCommasAndTrimmed(t *testing.T) {
	cfg := ConfigFromEnv(env(map[string]string{"ALERT_ZALO_CHAT_IDS": " a1 , b2,,c3 "}), nil)
	if want := []string{"a1", "b2", "c3"}; !slices.Equal(cfg.ZaloChatIDs, want) {
		t.Fatalf("got %q, want %q", cfg.ZaloChatIDs, want)
	}
}

func TestEmailRecipientsAreAdminAndSuperAdminOnly(t *testing.T) {
	roles := map[string]string{"a@x.vn": "admin", "b@x.vn": "super_admin", "c@x.vn": "user", "d@x.vn": "member"}
	cfg := ConfigFromEnv(env(nil), roles)
	slices.Sort(cfg.EmailTo)
	if want := []string{"a@x.vn", "b@x.vn"}; !slices.Equal(cfg.EmailTo, want) {
		t.Fatalf("got %q, want %q", cfg.EmailTo, want)
	}
}

func TestNoTokenMeansNoZaloChannelAndOneWarning(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	n := Build(Config{ZaloChatIDs: []string{"a"}, EmailTo: []string{"a@x.vn"}}, &fakeMailer{}, zap.New(core))
	if got := n.channelNames(); !slices.Equal(got, []string{"email"}) {
		t.Fatalf("channels %v, want only email", got)
	}
	if logs.Len() != 1 {
		t.Fatalf("%d warnings, want 1", logs.Len())
	}
}

func TestNoSMTPMeansEmailChannelIsSkipped(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	n := Build(Config{ZaloToken: "T", ZaloChatIDs: []string{"a"}, EmailTo: []string{"a@x.vn"}}, nil, zap.New(core))
	if got := n.channelNames(); !slices.Equal(got, []string{"zalo"}) {
		t.Fatalf("channels %v, want only zalo", got)
	}
	if logs.Len() != 1 {
		t.Fatalf("%d warnings, want 1", logs.Len())
	}
}

func TestATokenWithNoStaticIdsStillTurnsTheZaloChannelOn(t *testing.T) {
	dynamic := func(context.Context) ([]string, error) { return []string{"linked"}, nil }
	n := Build(Config{ZaloToken: "T", ZaloLinked: dynamic}, nil, zap.NewNop())
	if got := n.channelNames(); !slices.Equal(got, []string{"zalo"}) {
		t.Fatalf("channels %v, want zalo", got)
	}
}

func TestStaticIdsWithoutATokenSkipZalo(t *testing.T) {
	n := Build(Config{ZaloChatIDs: []string{"a"}}, nil, zap.NewNop())
	if len(n.channelNames()) != 0 {
		t.Fatalf("channels %v, want none", n.channelNames())
	}
}
