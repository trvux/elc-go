package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/u-huey/elc-go/internal/auth/domain"
)

// fakeZaloBot hands out queued updates one per call. The queue stands for messages that arrive
// just as a call starts. Like the real getUpdates, a message sent with arrive reaches the bot
// only while a call is waiting; otherwise it is lost.
type fakeZaloBot struct {
	mu      sync.Mutex
	queue   []domain.ZaloUpdate
	polls   int
	waits   []int                  // the wait asked for by each call, in seconds
	sec     time.Duration          // when set, an empty call waits wait*sec for arrive, then 408
	live    chan domain.ZaloUpdate // arrive hands a message to a waiting call through this
	lost    int                    // messages sent while no call was waiting
	replies []reply
	err     error // returned once the queue is empty, instead of ErrZaloNoUpdates
	block   chan struct{}
	batch   bool          // hand out the whole queue in one call
	delay   time.Duration // answer this late, ignoring the context (a reply already on the wire)
	empty   bool          // answer "ok, no events" instead of 408
	slowTo  string        // SendMessage to this chat blocks until its context ends
}

type reply struct{ ChatID, Text string }

func (b *fakeZaloBot) GetUpdates(ctx context.Context, wait int) ([]domain.ZaloUpdate, error) {
	b.mu.Lock()
	b.polls++
	b.waits = append(b.waits, wait)
	block, sec, live, queued := b.block, b.sec, b.live, len(b.queue) > 0
	b.mu.Unlock()
	if sec > 0 && !queued {
		timer := time.NewTimer(time.Duration(wait) * sec)
		defer timer.Stop()
		select {
		case u := <-live:
			return []domain.ZaloUpdate{u}, nil
		case <-timer.C:
			return nil, domain.ErrZaloNoUpdates
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if block != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-block:
		}
	}
	if b.delay > 0 {
		time.Sleep(b.delay)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.queue) == 0 {
		if b.empty {
			return []domain.ZaloUpdate{}, nil
		}
		if b.err != nil {
			return nil, b.err
		}
		return nil, domain.ErrZaloNoUpdates
	}
	if b.batch {
		out := b.queue
		b.queue = nil
		return out, nil
	}
	u := b.queue[0]
	b.queue = b.queue[1:]
	return []domain.ZaloUpdate{u}, nil
}

func (b *fakeZaloBot) SendMessage(ctx context.Context, chatID, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if chatID == b.slowTo {
		<-ctx.Done()
		return ctx.Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.replies = append(b.replies, reply{chatID, text})
	return nil
}

func (b *fakeZaloBot) waitsSeen() []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]int(nil), b.waits...)
}

// arrive is a message reaching Zalo now: a waiting call gets it, otherwise it is gone.
func (b *fakeZaloBot) arrive(u domain.ZaloUpdate) bool {
	select {
	case b.live <- u:
		return true
	default:
		b.mu.Lock()
		b.lost++
		b.mu.Unlock()
		return false
	}
}

func (b *fakeZaloBot) said() []reply {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]reply(nil), b.replies...)
}

type fakeCode struct {
	userID  string
	expires time.Time
	used    bool
}

// fakeZaloRepo follows the rules of the SQL repository, in memory.
type fakeZaloRepo struct {
	mu          sync.Mutex
	codes       map[string]*fakeCode // by hash
	chats       map[string]string    // user -> chat
	names       map[string]string    // user -> display name from Zalo
	accounts    map[string]string    // user -> account name
	linkErr     error
	hangGetLink bool // GetLink blocks until its context ends
	linkErrOnce bool // linkErr applies to the first Link call only
	linkCalls   int
}

func newFakeZaloRepo(accounts map[string]string) *fakeZaloRepo {
	return &fakeZaloRepo{codes: map[string]*fakeCode{}, chats: map[string]string{}, names: map[string]string{}, accounts: accounts}
}

func (r *fakeZaloRepo) ReplaceCode(_ context.Context, userID, hash string, exp time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for h, c := range r.codes {
		if c.userID == userID {
			delete(r.codes, h)
		}
	}
	r.codes[hash] = &fakeCode{userID: userID, expires: exp}
	return nil
}

func (r *fakeZaloRepo) Link(ctx context.Context, hash, chat, name string, now time.Time) (domain.ZaloLinkResult, error) {
	if err := ctx.Err(); err != nil { // like pgx: a cancelled context fails the query
		return domain.ZaloLinkResult{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.linkCalls++
	if r.linkErr != nil {
		err := r.linkErr
		if r.linkErrOnce {
			r.linkErr = nil
		}
		return domain.ZaloLinkResult{}, err
	}
	c, ok := r.codes[hash]
	if !ok {
		return domain.ZaloLinkResult{}, nil
	}
	acct := r.accounts[c.userID]
	if c.used {
		if r.chats[c.userID] == chat {
			return domain.ZaloLinkResult{Outcome: domain.ZaloAlreadyLinked, AccountName: acct}, nil
		}
		return domain.ZaloLinkResult{}, nil
	}
	if !now.Before(c.expires) {
		return domain.ZaloLinkResult{}, nil
	}
	for u, ch := range r.chats {
		if ch == chat && u != c.userID {
			return domain.ZaloLinkResult{Outcome: domain.ZaloChatTaken, AccountName: acct}, nil
		}
	}
	old := r.chats[c.userID]
	r.chats[c.userID], r.names[c.userID] = chat, name
	c.used = true
	if old == chat {
		old = ""
	}
	return domain.ZaloLinkResult{Outcome: domain.ZaloLinkedNow, AccountName: acct, ReplacedChatID: old}, nil
}

func (r *fakeZaloRepo) GetLink(ctx context.Context, userID string) (bool, string, error) {
	if r.hangGetLink {
		<-ctx.Done()
		return false, "", ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.chats[userID]
	return ok, r.names[userID], nil
}

func (r *fakeZaloRepo) CancelCode(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for h, c := range r.codes {
		if c.userID == userID {
			delete(r.codes, h)
		}
	}
	return nil
}

func (r *fakeZaloRepo) Unlink(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.chats, userID)
	delete(r.names, userID)
	for h, c := range r.codes {
		if c.userID == userID {
			delete(r.codes, h)
		}
	}
	return nil
}

type zaloRig struct {
	svc  *ZaloLinkService
	bot  *fakeZaloBot
	repo *fakeZaloRepo
	now  *time.Time
}

func newZaloRig(t *testing.T) *zaloRig {
	t.Helper()
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	rig := &zaloRig{
		bot:  &fakeZaloBot{},
		repo: newFakeZaloRepo(map[string]string{"u1": "Admin Một", "u2": "Admin Hai"}),
		now:  &now,
	}
	rig.svc = NewZaloLinkService(rig.bot, rig.repo, nil)
	rig.svc.now = func() time.Time { return *rig.now }
	// A getUpdates "second" is a millisecond here, so budgets of a few dozen milliseconds still
	// leave room for a wait.
	rig.svc.second, rig.svc.margin = time.Millisecond, 3*time.Millisecond
	return rig
}

func (r *zaloRig) say(chat, text string) {
	r.bot.queue = append(r.bot.queue, domain.ZaloUpdate{ChatID: chat, SenderName: "Người " + chat, Text: text})
}

func (r *zaloRig) code(t *testing.T, user string) string {
	t.Helper()
	code, _, err := r.svc.NewCode(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func (r *zaloRig) poll(t *testing.T, user string) bool {
	t.Helper()
	linked, err := r.svc.Poll(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return linked
}

func TestNewCodeLooksLikeELCAndExpiresInTenMinutes(t *testing.T) {
	rig := newZaloRig(t)
	code, exp, err := rig.svc.NewCode(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 12 || !strings.HasPrefix(code, "ELC-") {
		t.Errorf("code %q is not ELC-XXXXXXXX", code)
	}
	for _, c := range code[4:] {
		if !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", c) {
			t.Errorf("code %q has %q, which is not Crockford base32", code, c)
		}
	}
	if want := rig.now.Add(10 * time.Minute); !exp.Equal(want) {
		t.Errorf("expires %v, want %v", exp, want)
	}
}

func TestTheCodeIsStoredHashed(t *testing.T) {
	rig := newZaloRig(t)
	code := rig.code(t, "u1")
	sum := sha256.Sum256([]byte(code[4:]))
	want := hex.EncodeToString(sum[:])
	if _, ok := rig.repo.codes[want]; !ok || len(rig.repo.codes) != 1 {
		t.Fatalf("repo holds %v, want only the SHA-256 of the code", rig.repo.codes)
	}
	for h := range rig.repo.codes {
		if strings.Contains(strings.ToUpper(h), code[4:]) {
			t.Errorf("stored value %q contains the code", h)
		}
	}
}

func TestAValidCodeLinksTheSendersChatAndRepliesOnce(t *testing.T) {
	rig := newZaloRig(t)
	rig.say("chat-1", rig.code(t, "u1"))
	if !rig.poll(t, "u1") {
		t.Fatal("poll says not linked")
	}
	if rig.repo.chats["u1"] != "chat-1" {
		t.Errorf("linked chat %q", rig.repo.chats["u1"])
	}
	got := rig.bot.said()
	if len(got) != 1 || got[0].ChatID != "chat-1" || !strings.Contains(got[0].Text, "Admin Một") {
		t.Fatalf("replies %+v, want one to chat-1 naming the account", got)
	}
}

func TestAWrongCodeGetsNoReply(t *testing.T) {
	rig := newZaloRig(t)
	rig.code(t, "u1")
	rig.say("stranger", "ELC-ZZZZZZZZ")
	rig.say("stranger", "xin chào bot")
	if rig.poll(t, "u1") {
		t.Fatal("linked on a wrong code")
	}
	if got := rig.bot.said(); len(got) != 0 {
		t.Errorf("bot replied %+v", got)
	}
}

func TestAnExpiredOrUsedCodeLinksNothing(t *testing.T) {
	rig := newZaloRig(t)
	expired := rig.code(t, "u1")
	*rig.now = rig.now.Add(10*time.Minute + time.Second)
	rig.say("chat-1", expired)
	if rig.poll(t, "u1") {
		t.Error("an expired code linked")
	}

	used := rig.code(t, "u2")
	rig.say("chat-2", used)
	rig.say("chat-3", used)
	rig.poll(t, "u2")
	if rig.repo.chats["u2"] != "chat-2" {
		t.Errorf("first sender should win, got %q", rig.repo.chats["u2"])
	}
	if _, ok := rig.repo.chats["u1"]; ok {
		t.Error("u1 got linked")
	}
	if got := rig.bot.said(); len(got) != 1 || got[0].ChatID != "chat-2" {
		t.Errorf("replies %+v, want only one to chat-2", got)
	}
}

func TestWrongCodesFiveTimesMuteThatChatForAnHour(t *testing.T) {
	rig := newZaloRig(t)
	code := rig.code(t, "u1")
	for i := 0; i < 5; i++ {
		rig.say("guesser", fmt.Sprintf("ELC-AAAAAAA%d", i))
	}
	rig.say("guesser", code) // right code, but the chat is muted by now
	if rig.poll(t, "u1") {
		t.Fatal("a muted chat linked")
	}
	callsBefore := rig.repo.linkCalls

	*rig.now = rig.now.Add(61 * time.Minute)
	code = rig.code(t, "u1")
	rig.say("guesser", code)
	if !rig.poll(t, "u1") {
		t.Fatal("the chat is still muted after an hour")
	}
	if callsBefore != 5 {
		t.Errorf("the muted chat still cost %d lookups, want 5", callsBefore)
	}
}

func TestOtherChatsAreNotMutedByAGuesser(t *testing.T) {
	rig := newZaloRig(t)
	code := rig.code(t, "u1")
	for i := 0; i < 6; i++ {
		rig.say("guesser", fmt.Sprintf("ELC-AAAAAAA%d", i))
	}
	rig.say("honest", code)
	if !rig.poll(t, "u1") {
		t.Fatal("an honest chat was blocked")
	}
}

func TestTwoAdminsPollingAtOnceLoseNoUpdate(t *testing.T) {
	rig := newZaloRig(t)
	c1, c2 := rig.code(t, "u1"), rig.code(t, "u2")
	rig.say("chat-1", c1)
	rig.say("chat-2", c2)
	var wg sync.WaitGroup
	res := make([]bool, 2)
	for i, u := range []string{"u1", "u2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i], _ = rig.svc.Poll(context.Background(), u)
		}()
	}
	wg.Wait()
	if !res[0] || !res[1] {
		t.Fatalf("polls said %v, want both linked", res)
	}
}

func TestAnotherAdminsPollLinkedMeSoMyPollSaysLinked(t *testing.T) {
	rig := newZaloRig(t)
	c1, c2 := rig.code(t, "u1"), rig.code(t, "u2")
	rig.say("chat-1", c1)
	rig.say("chat-2", c2)
	if !rig.poll(t, "u2") { // u2 takes both updates
		t.Fatal("u2 not linked")
	}
	if !rig.poll(t, "u1") { // nothing left for u1 to read, yet it is linked
		t.Fatal("u1's poll says not linked although the database has the link")
	}
}

func TestNoUpdatesIsNotAnError(t *testing.T) {
	rig := newZaloRig(t)
	rig.code(t, "u1")
	linked, err := rig.svc.Poll(context.Background(), "u1")
	if err != nil || linked {
		t.Fatalf("got %v, %v; want false, nil", linked, err)
	}
	if rig.bot.polls != 1 {
		t.Errorf("polled %d times after a 408, want 1", rig.bot.polls)
	}
}

func TestOtherZaloErrorsAreReturned(t *testing.T) {
	rig := newZaloRig(t)
	rig.bot.err = errors.New("zalo: token không hợp lệ (401)")
	if _, err := rig.svc.Poll(context.Background(), "u1"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v, want the 401", err)
	}
}

func TestPollStopsAfterTwentyUpdates(t *testing.T) {
	rig := newZaloRig(t)
	for i := 0; i < 30; i++ {
		rig.say("noise", "chào")
	}
	rig.poll(t, "u1")
	if rig.bot.polls != 20 {
		t.Errorf("read %d updates, want 20", rig.bot.polls)
	}
}

func TestPollStopsAtItsDeadlineAndDoesNotHoldOthersLonger(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.budget = 150 * time.Millisecond
	rig.bot.block = make(chan struct{}) // getUpdates hangs until the deadline
	done := make(chan struct{})
	go func() { _, _ = rig.svc.Poll(context.Background(), "u1"); close(done) }()
	time.Sleep(30 * time.Millisecond)

	start := time.Now()
	// waits for the lock, then gives up with the budget; Zalo never answered it either, so it says so
	linked, err := rig.svc.Poll(context.Background(), "u2")
	if linked || (err != nil && !errors.Is(err, domain.ErrZaloTimeout)) {
		t.Fatalf("got %v, %v", linked, err)
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Errorf("second poll took %v", d)
	}
	<-done
}

func TestTheSameUpdateDeliveredTwiceLinksOnceAndRepliesOnce(t *testing.T) {
	rig := newZaloRig(t)
	code := rig.code(t, "u1")
	rig.say("chat-1", code)
	rig.say("chat-1", code)
	rig.poll(t, "u1")
	if got := rig.bot.said(); len(got) != 1 {
		t.Errorf("replies %+v, want 1", got)
	}
}

func TestACodeIsFoundInsideASentence(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"as shown", "ELC-%s"},
		{"lower case", "elc-%s"},
		{"no prefix", "%s"},
		{"in a sentence", "Mã của em là ELC-%s nhé anh"},
		{"prefix without dash", "ELC %s"},
		{"split by a space", "%s"},
		{"split by a dash", "%s"},
	} {
		rig := newZaloRig(t)
		raw := rig.code(t, "u1")[4:]
		text := fmt.Sprintf(tc.text, raw)
		switch tc.name {
		case "lower case":
			text = strings.ToLower(text)
		case "split by a space":
			text = raw[:4] + " " + raw[4:]
		case "split by a dash":
			text = "ELC-" + raw[:4] + "-" + raw[4:]
		}
		rig.say("chat-1", text)
		if !rig.poll(t, "u1") {
			t.Errorf("%s: %q did not link", tc.name, text)
		}
	}
}

func TestANewCodeReplacesTheOldOne(t *testing.T) {
	rig := newZaloRig(t)
	old := rig.code(t, "u1")
	rig.code(t, "u1")
	if len(rig.repo.codes) != 1 {
		t.Fatalf("%d codes stored for one user", len(rig.repo.codes))
	}
	rig.say("chat-1", old)
	if rig.poll(t, "u1") {
		t.Error("the old code still works")
	}
}

func TestAChatThatBelongsToAnotherAdminIsRefusedQuietly(t *testing.T) {
	rig := newZaloRig(t)
	rig.say("chat-1", rig.code(t, "u1"))
	rig.poll(t, "u1")
	rig.bot.replies = nil

	rig.say("chat-1", rig.code(t, "u2"))
	if rig.poll(t, "u2") {
		t.Error("the chat moved to u2")
	}
	if rig.repo.chats["u1"] != "chat-1" {
		t.Error("u1 lost the chat")
	}
	if got := rig.bot.said(); len(got) != 0 {
		t.Errorf("bot replied %+v", got)
	}
}

func TestMessagesWithoutTextAreSkipped(t *testing.T) {
	rig := newZaloRig(t)
	rig.bot.queue = append(rig.bot.queue, domain.ZaloUpdate{ChatID: "c", Text: ""}, domain.ZaloUpdate{ChatID: "", Text: "ELC-AAAAAAAA"})
	rig.poll(t, "u1")
	if rig.repo.linkCalls != 0 {
		t.Errorf("%d lookups for messages with no text or no chat", rig.repo.linkCalls)
	}
}

func TestRepositoryErrorFailsThePoll(t *testing.T) {
	rig := newZaloRig(t)
	rig.say("chat-1", rig.code(t, "u1"))
	rig.repo.linkErr = errors.New("database down")
	if _, err := rig.svc.Poll(context.Background(), "u1"); err == nil {
		t.Fatal("want an error")
	}
}

func TestStatusAndUnlink(t *testing.T) {
	rig := newZaloRig(t)
	ctx := context.Background()
	if linked, _, _ := rig.svc.Status(ctx, "u1"); linked {
		t.Fatal("linked before anything")
	}
	rig.say("chat-1", rig.code(t, "u1"))
	rig.poll(t, "u1")
	linked, name, err := rig.svc.Status(ctx, "u1")
	if err != nil || !linked || name != "Người chat-1" {
		t.Fatalf("status %v %q %v", linked, name, err)
	}
	if err := rig.svc.Unlink(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if linked, _, _ := rig.svc.Status(ctx, "u1"); linked {
		t.Error("still linked after unlink")
	}
}

func TestCancelCodeKeepsTheLinkAndSpoilsTheWaitingCode(t *testing.T) {
	rig := newZaloRig(t)
	ctx := context.Background()
	rig.say("chat-1", rig.code(t, "u1"))
	rig.poll(t, "u1")
	waiting := rig.code(t, "u1") // a new code while already linked
	if err := rig.svc.CancelCode(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if linked, _, _ := rig.svc.Status(ctx, "u1"); !linked {
		t.Error("the real link was dropped")
	}
	rig.say("chat-2", waiting)
	rig.poll(t, "u1")
	if _, name, _ := rig.svc.Status(ctx, "u1"); name != "Người chat-1" {
		t.Errorf("the cancelled code still linked a new chat: %q", name)
	}
}

func TestADatabaseErrorOnTheFirstMessageDoesNotLoseTheNext(t *testing.T) {
	rig := newZaloRig(t)
	rig.bot.batch = true
	rig.say("chat-1", rig.code(t, "u1"))
	rig.say("chat-2", rig.code(t, "u2"))
	rig.repo.linkErr, rig.repo.linkErrOnce = errors.New("database blip"), true
	if _, err := rig.svc.Poll(context.Background(), "u2"); err == nil {
		t.Fatal("want the first error back")
	}
	if rig.repo.chats["u2"] != "chat-2" {
		t.Error("the message after the failed one was dropped; Zalo will not send it again")
	}
}

func TestTheDeadlineArrivingMidBatchStillLinksTheMessagesAlreadyRead(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.budget = 30 * time.Millisecond
	rig.bot.batch = true
	rig.bot.delay = 80 * time.Millisecond // the answer lands after the deadline
	rig.say("chat-1", rig.code(t, "u1"))
	rig.say("chat-2", rig.code(t, "u2"))
	if !rig.poll(t, "u1") {
		t.Error("u1 not linked")
	}
	if rig.repo.chats["u2"] != "chat-2" {
		t.Error("u2's message was dropped")
	}
	if len(rig.bot.said()) != 2 {
		t.Errorf("replies %+v, want 2", rig.bot.said())
	}
}

func TestAnEmptyOkAnswerEndsThePollInsteadOfSpinning(t *testing.T) {
	rig := newZaloRig(t)
	rig.bot.empty = true
	done := make(chan struct{})
	go func() { rig.poll(t, "u1"); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("poll kept calling getUpdates on empty answers")
	}
	if rig.bot.polls > 2 {
		t.Errorf("%d calls for nothing", rig.bot.polls)
	}
}

func TestOnlyCodesWithTheELCPrefixCountAsWrong(t *testing.T) {
	rig := newZaloRig(t)
	code := rig.code(t, "u1")
	for i := 0; i < 6; i++ {
		rig.say("admin", "data text") // two 4-letter words: looks like a bare code
	}
	rig.say("admin", code)
	if !rig.poll(t, "u1") {
		t.Fatal("ordinary chatter muted the admin")
	}
}

func TestMovingToAnotherChatTellsTheOldOne(t *testing.T) {
	rig := newZaloRig(t)
	rig.say("chat-old", rig.code(t, "u1"))
	rig.poll(t, "u1")
	rig.bot.replies = nil
	rig.say("chat-new", rig.code(t, "u1"))
	rig.poll(t, "u1")
	got := rig.bot.said()
	if len(got) != 2 || got[1].ChatID != "chat-old" || !strings.Contains(got[1].Text, "Admin Một") {
		t.Fatalf("replies %+v, want the confirmation and a notice to chat-old", got)
	}
}

func TestASlowReplyDoesNotUseUpTheNextMessagesTime(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.handleBudget, rig.svc.replyBudget = 100*time.Millisecond, 100*time.Millisecond
	rig.bot.batch = true
	rig.bot.slowTo = "chat-1" // its confirmation hangs until the reply budget ends
	rig.say("chat-1", rig.code(t, "u1"))
	rig.say("chat-2", rig.code(t, "u2"))
	rig.poll(t, "u1")
	if rig.repo.chats["u1"] != "chat-1" || rig.repo.chats["u2"] != "chat-2" {
		t.Errorf("links %v, want both: a slow reply must not starve the next message", rig.repo.chats)
	}
}

func TestThePollsFinalReadHasItsOwnDeadline(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.statusBudget = 50 * time.Millisecond
	rig.repo.hangGetLink = true
	start := time.Now()
	if _, err := rig.svc.Poll(context.Background(), "u1"); err == nil {
		t.Fatal("want an error when the database does not answer")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("poll took %v", d)
	}
}

// A Zalo that never answers is a failure to report, not "no new messages".
func TestPollWhenZaloNeverAnswersReportsATimeoutNotNoUpdates(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.budget = 50 * time.Millisecond
	rig.bot.block = make(chan struct{})
	linked, err := rig.svc.Poll(context.Background(), "u1")
	var zerr *domain.ZaloAPIError
	if linked || !errors.As(err, &zerr) || !strings.Contains(err.Error(), "quá chậm") {
		t.Fatalf("got %v, %v, want a ZaloAPIError saying Zalo is too slow", linked, err)
	}
}

// Messages already read before the deadline still count: a deadline after real work is not a failure.
func TestPollDeadlineAfterReadingSomethingIsNotAnError(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.budget = 150 * time.Millisecond
	rig.say("noise", "chào")
	rig.bot.block = nil
	rig.bot.delay = 200 * time.Millisecond // the first answer comes after the deadline, ignoring ctx
	if _, err := rig.svc.Poll(context.Background(), "u1"); err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestPollCancelledByTheCallerIsTheCallersError(t *testing.T) {
	rig := newZaloRig(t)
	rig.bot.block = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	if _, err := rig.svc.Poll(ctx, "u1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

// Taking the lock late, with less time left than one long-poll needs, must not look like a Zalo failure.
func TestPollThatWaitedForTheLockAndHasNoTimeLeftReadsTheDatabaseInstead(t *testing.T) {
	rig := newZaloRig(t)
	rig.svc.budget = 300 * time.Millisecond
	rig.svc.minRemaining = 200 * time.Millisecond
	rig.bot.block = make(chan struct{})
	done := make(chan struct{})
	go func() { _, _ = rig.svc.Poll(context.Background(), "u1"); close(done) }()
	time.Sleep(30 * time.Millisecond)
	linked, err := rig.svc.Poll(context.Background(), "u2")
	if err != nil || linked {
		t.Fatalf("got %v, %v, want a plain not-linked", linked, err)
	}
	<-done
	if rig.bot.polls != 1 {
		t.Errorf("the late poll still called getUpdates (%d calls)", rig.bot.polls)
	}
}

// longPollRig is a bot that behaves like the real one: a call waits, and only a message that
// arrives during the wait is handed over.
func longPollRig(t *testing.T) *zaloRig {
	t.Helper()
	rig := newZaloRig(t)
	rig.bot.sec = 10 * time.Millisecond
	rig.bot.live = make(chan domain.ZaloUpdate)
	rig.svc.second, rig.svc.margin = 10*time.Millisecond, 30*time.Millisecond
	return rig
}

// sendAt sends a message to the bot after d, retrying a few times like an admin who sees no answer.
func (r *zaloRig) sendAt(d time.Duration, chat, text string) {
	go func() {
		time.Sleep(d)
		u := domain.ZaloUpdate{ChatID: chat, SenderName: "Người " + chat, Text: text}
		for i := 0; i < 50 && !r.bot.arrive(u); i++ {
			time.Sleep(time.Millisecond)
		}
	}()
}

// Production, 2026-12-07: the admin sent the code, then pressed "check"; a 3-second getUpdates
// found nothing because Zalo had not kept the message. A Poll must be a long wait that is open
// while the admin sends the code.
func TestPollWaitsLongEnoughForTheCodeSentWhileItWaits(t *testing.T) {
	rig := longPollRig(t)
	code := rig.code(t, "u1")
	rig.sendAt(60*time.Millisecond, "chat-1", code) // 6 "seconds" into the wait
	linked, err := rig.svc.Poll(context.Background(), "u1")
	if err != nil || !linked {
		t.Fatalf("got %v, %v; want linked by the message sent during the wait", linked, err)
	}
	if rig.bot.waits[0] < 20 {
		t.Errorf("first getUpdates waited %d s, want a long wait (20 s or more)", rig.bot.waits[0])
	}
}

func TestPollReturnsAsSoonAsTheAdminIsLinked(t *testing.T) {
	rig := longPollRig(t)
	code := rig.code(t, "u1")
	rig.sendAt(30*time.Millisecond, "chat-1", code)
	if !rig.poll(t, "u1") {
		t.Fatal("not linked")
	}
	if len(rig.bot.waits) != 1 {
		t.Errorf("getUpdates calls %v, want exactly one: the poll must stop once linked", rig.bot.waits)
	}
}

// A holds the lock and reads B's code. B, waiting for the lock, must hear it at once, not when
// A's long wait ends.
func TestAPollWaitingForTheLockHearsWhenTheHolderLinksIt(t *testing.T) {
	rig := longPollRig(t)
	rig.svc.budget = 2 * time.Second
	c1, c2 := rig.code(t, "u1"), rig.code(t, "u2")
	aDone := make(chan struct{})
	go func() { _, _ = rig.svc.Poll(context.Background(), "u1"); close(aDone) }()
	time.Sleep(30 * time.Millisecond) // A holds the lock, waiting in getUpdates
	bDone := make(chan bool, 1)
	go func() { linked, _ := rig.svc.Poll(context.Background(), "u2"); bDone <- linked }()
	time.Sleep(30 * time.Millisecond) // B waits for the lock
	rig.sendAt(0, "chat-2", c2)
	select {
	case linked := <-bDone:
		if !linked {
			t.Fatal("B returned not linked")
		}
	case <-time.After(time.Second):
		t.Fatal("B did not hear that A linked it")
	}
	select {
	case <-aDone:
		t.Fatal("A ended; the test meant A to still hold the lock")
	default:
	}
	if w := rig.bot.waitsSeen(); len(w) > 2 {
		t.Errorf("getUpdates calls %v: B must not have called getUpdates itself", w)
	}
	rig.sendAt(0, "chat-1", c1)
	<-aDone
}

func TestSomeoneElsesMessageDoesNotEndTheWait(t *testing.T) {
	rig := longPollRig(t)
	code := rig.code(t, "u1")
	rig.sendAt(20*time.Millisecond, "noise", "xin chào")
	rig.sendAt(80*time.Millisecond, "chat-1", code)
	if !rig.poll(t, "u1") {
		t.Fatal("the wait ended on the chatter and missed the code")
	}
	if len(rig.bot.waits) < 2 {
		t.Errorf("getUpdates calls %v, want a second wait after the chatter", rig.bot.waits)
	}
}

func TestEachWaitFitsInWhatIsLeftOfTheBudget(t *testing.T) {
	rig := longPollRig(t)
	rig.svc.budget = 100 * time.Millisecond // 10 "seconds", 3 kept for the round trip
	linked, err := rig.svc.Poll(context.Background(), "u1")
	if err != nil || linked {
		t.Fatalf("got %v, %v", linked, err)
	}
	if len(rig.bot.waits) != 1 || rig.bot.waits[0] > 7 || rig.bot.waits[0] < 5 {
		t.Errorf("waits %v, want one wait of about 7 s that ends before the deadline", rig.bot.waits)
	}
}

func TestAWaitingPollKeepsWaitingWhenTheHoldersMessageWasNotForIt(t *testing.T) {
	rig := longPollRig(t)
	rig.svc.budget = 600 * time.Millisecond
	c1 := rig.code(t, "u1")
	rig.code(t, "u2")
	aDone := make(chan struct{})
	go func() { _, _ = rig.svc.Poll(context.Background(), "u1"); close(aDone) }()
	time.Sleep(30 * time.Millisecond)
	bDone := make(chan bool, 1)
	go func() { linked, _ := rig.svc.Poll(context.Background(), "u2"); bDone <- linked }()
	time.Sleep(30 * time.Millisecond)
	rig.sendAt(0, "chat-1", c1) // A's own code: B is woken, finds itself not linked, waits on
	<-aDone
	if linked := <-bDone; linked {
		t.Fatal("B linked by someone else's code")
	}
}

func TestTheDefaultPollIsALongWaitThatTheHandlerOutlasts(t *testing.T) {
	svc := NewZaloLinkService(&fakeZaloBot{}, newFakeZaloRepo(nil), nil)
	ctx, cancel := context.WithTimeout(context.Background(), svc.budget)
	defer cancel()
	if w := svc.waitFor(ctx); w < 20 || w > 25 {
		t.Errorf("first wait %d s, want 20 to 25", w)
	}
	if ZaloPollBudget > 30*time.Second {
		t.Errorf("budget %v: keep it near 25 s so the page's loop stays quick", ZaloPollBudget)
	}
}
