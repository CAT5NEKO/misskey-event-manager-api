package notifier

import (
	"fmt"
	"log"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
)

type NotificationSender interface {
	Send(host, token, body string) bool
}

type senderFunc func(host, token, body string) bool

func (f senderFunc) Send(host, token, body string) bool {
	return f(host, token, body)
}

type EventDayTargetStore interface {
	ListEventDayNotificationTargets(dayStart, dayEnd time.Time, dateKey string) ([]model.EventDayNotificationTarget, error)
	ClaimEventDayNotification(eventID, userID uuid.UUID, dateKey string, dayStart, dayEnd time.Time) (bool, error)
}

type EventDayUserStore interface {
	FindByID(id uuid.UUID) (*model.User, error)
	DecryptToken(user *model.User) (string, error)
}

type EventDayNotifierOptions struct {
	PublicURL string
	Now       func() time.Time
	Location  *time.Location
}

type EventDayNotifier struct {
	targets   EventDayTargetStore
	users     EventDayUserStore
	sender    NotificationSender
	publicURL string
	now       func() time.Time
	loc       *time.Location
}

type eventDayWindow struct {
	Start time.Time
	End   time.Time
	Date  string
}

func NewEventDayNotifier(targets EventDayTargetStore, users EventDayUserStore, sender NotificationSender, opts EventDayNotifierOptions) *EventDayNotifier {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	return &EventDayNotifier{
		targets: targets, users: users, sender: sender,
		publicURL: opts.PublicURL, now: now, loc: loc,
	}
}

func eventDayWindowFor(now time.Time, loc *time.Location) eventDayWindow {
	if loc == nil {
		loc = time.Local
	}
	local := now.In(loc)
	year, month, day := local.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	return eventDayWindow{
		Start: start.UTC(),
		End:   end.UTC(),
		Date:  start.Format("2006-01-02"),
	}
}

func (n *EventDayNotifier) NotifyDue() {
	window := eventDayWindowFor(n.now(), n.loc)
	targets, err := n.targets.ListEventDayNotificationTargets(window.Start, window.End, window.Date)
	if err != nil {
		log.Printf("event day notification check error: %v", err)
		return
	}
	for _, target := range targets {
		n.notifyTarget(target, window)
	}
}

func (n *EventDayNotifier) notifyTarget(target model.EventDayNotificationTarget, window eventDayWindow) {
	user, err := n.users.FindByID(target.UserID)
	if err != nil || user == nil || !user.IsActive {
		return
	}
	token, err := n.users.DecryptToken(user)
	if err != nil {
		log.Printf("failed to decrypt token for user %s: %v", user.ID, err)
		return
	}
	claimed, err := n.targets.ClaimEventDayNotification(target.EventID, target.UserID, window.Date, window.Start, window.End)
	if err != nil {
		log.Printf("failed to claim event day notification for event %s user %s: %v", target.EventID, target.UserID, err)
		return
	}
	if !claimed {
		return
	}
	body := buildEventDayNotificationBody(target.Title, target.EventID, n.publicURL, user.MisskeyHost)
	if !n.sender.Send(user.MisskeyHost, token, body) {
		log.Printf("event day notification delivery failed for event %s user %s", target.EventID, target.UserID)
	}
}

func buildEventDayNotificationBody(title string, eventID uuid.UUID, eventURLBase, recipientHost string) string {
	return fmt.Sprintf("[本日開催] %s\n本日はイベントの開催日です。%s", title, eventLink(eventURLBase, eventID, recipientHost))
}
