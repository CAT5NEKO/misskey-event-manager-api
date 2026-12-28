package integration

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

func ptr[T any](v T) *T {
	return &v
}

func TestEventRepoCharacterizationRoundTrip(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "event-char-creator")
	repo := repository.NewEventRepo(db)

	eventDate := time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)
	deadline := time.Date(2030, 1, 1, 5, 6, 0, 0, time.UTC)
	ev := &model.Event{
		CreatorID:          creator,
		Title:              "title-marker",
		Description:        ptr("description-marker"),
		Location:           ptr("location-marker"),
		Notes:              ptr("notes-marker"),
		ContactURL:         ptr("https://discord.gg/event-marker"),
		EventDate:          &eventDate,
		Deadline:           &deadline,
		NotificationTiming: []int{15, 90},
		Status:             model.EventStatusActive,
		LinkOnly:           true,
		LoginRequired:      true,
		ScheduleMode:       model.EventScheduleModeAmbiguous,
		CandidateDates:     pq.StringArray{"2030-01-02", "2030-01-03"},
	}
	if err := repo.Create(ev); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.FindByID(ev.ID)
	if err != nil || got == nil {
		t.Fatalf("FindByID: %v %v", got, err)
	}
	if got.Title != "title-marker" || got.Description == nil || *got.Description != "description-marker" ||
		got.Location == nil || *got.Location != "location-marker" ||
		got.Notes == nil || *got.Notes != "notes-marker" ||
		got.ContactURL == nil || *got.ContactURL != "https://discord.gg/event-marker" {
		t.Errorf("text fields not round-tripped: %+v", got)
	}
	if got.EventDate == nil || !got.EventDate.Equal(eventDate) || got.Deadline == nil || !got.Deadline.Equal(deadline) {
		t.Errorf("dates not round-tripped: event_date=%v deadline=%v", got.EventDate, got.Deadline)
	}
	if len(got.NotificationTiming) != 2 || got.NotificationTiming[0] != 15 || got.NotificationTiming[1] != 90 {
		t.Errorf("notification timing = %v, want [15 90]", got.NotificationTiming)
	}
	if got.Status != model.EventStatusActive || !got.LinkOnly || !got.LoginRequired ||
		got.ScheduleMode != model.EventScheduleModeAmbiguous {
		t.Errorf("flags/mode not round-tripped: %+v", got)
	}
	if len(got.CandidateDates) != 2 || got.CandidateDates[0] != "2030-01-02" || got.CandidateDates[1] != "2030-01-03" {
		t.Errorf("candidate dates = %v", got.CandidateDates)
	}

	got.Title = "title-updated"
	got.Description = ptr("description-updated")
	got.Location = ptr("location-updated")
	got.Notes = ptr("notes-updated")
	got.ContactURL = ptr("https://example.com/event-updated")
	got.Status = model.EventStatusCancelled
	got.LinkOnly = false
	got.LoginRequired = false
	got.NotificationTiming = []int{30}
	if err := repo.Update(got, false, nil, false, uuid.Nil); err != nil {
		t.Fatalf("Update: %v", err)
	}
	after, err := repo.FindByID(ev.ID)
	if err != nil || after == nil {
		t.Fatalf("FindByID after update: %v %v", after, err)
	}
	if after.Title != "title-updated" || after.Description == nil || *after.Description != "description-updated" ||
		after.Location == nil || *after.Location != "location-updated" ||
		after.Notes == nil || *after.Notes != "notes-updated" ||
		after.ContactURL == nil || *after.ContactURL != "https://example.com/event-updated" ||
		after.Status != model.EventStatusCancelled || after.LinkOnly || after.LoginRequired {
		t.Errorf("updated fields mismatch: %+v", after)
	}
	if len(after.NotificationTiming) != 1 || after.NotificationTiming[0] != 30 {
		t.Errorf("updated notification timing = %v", after.NotificationTiming)
	}
	if len(after.CandidateDates) != 2 || after.CandidateDates[0] != "2030-01-02" || after.CandidateDates[1] != "2030-01-03" {
		t.Errorf("candidate dates should be preserved: %v", after.CandidateDates)
	}

	all, total, err := repo.ListAll(1, 10)
	if err != nil || total != 1 || len(all) != 1 {
		t.Fatalf("ListAll = len:%d total:%d err:%v", len(all), total, err)
	}
	if all[0].Title != "title-updated" || all[0].Description == nil || *all[0].Description != "description-updated" ||
		all[0].Location == nil || *all[0].Location != "location-updated" ||
		all[0].Notes == nil || *all[0].Notes != "notes-updated" || all[0].Status != model.EventStatusCancelled {
		t.Errorf("ListAll row mismatch: %+v", all[0])
	}
}

func TestEventRepoCharacterizationCreatePreservesFieldOrder(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "event-char-order")
	svc := newService(t, db)
	eventDate := time.Date(2030, 2, 3, 4, 5, 0, 0, time.UTC)
	deadline := time.Date(2030, 2, 2, 3, 4, 0, 0, time.UTC)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "order-title",
		"description":         "order-description",
		"location":            "order-location",
		"notes":               "order-notes",
		"event_date":          eventDate,
		"deadline":            deadline,
		"notification_timing": []int{10, 20},
		"link_only":           true,
		"login_required":      true,
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ev.Title != "order-title" || ev.Description == nil || *ev.Description != "order-description" ||
		ev.Location == nil || *ev.Location != "order-location" ||
		ev.Notes == nil || *ev.Notes != "order-notes" || !ev.LinkOnly || !ev.LoginRequired {
		t.Errorf("created event mismatch: %+v", ev)
	}
	repo := repository.NewEventRepo(db)
	got, err := repo.FindByID(ev.ID)
	if err != nil || got == nil {
		t.Fatalf("FindByID: %v %v", got, err)
	}
	if got.Title != "order-title" || got.Description == nil || *got.Description != "order-description" ||
		got.Location == nil || *got.Location != "order-location" ||
		got.Notes == nil || *got.Notes != "order-notes" || !got.LinkOnly || !got.LoginRequired {
		t.Errorf("created event stored mismatch: %+v", got)
	}
}

func TestUserRepoCharacterizationRoundTrip(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	repo := repository.NewUserRepo(db, nil)

	u := &model.User{
		MisskeyUserID:   "misskey-id-marker",
		MisskeyUsername: "username-marker",
		MisskeyHost:     "host-marker.example",
		MisskeyToken:    "token-marker",
		Name:            "name-marker",
		AvatarURL:       ptr("avatar-marker"),
		IsAdmin:         true,
		IsActive:        true,
	}
	if err := repo.Create(u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := repo.FindByID(u.ID)
	if err != nil || got == nil {
		t.Fatalf("FindByID: %v %v", got, err)
	}
	if got.MisskeyUserID != "misskey-id-marker" || got.MisskeyUsername != "username-marker" ||
		got.MisskeyHost != "host-marker.example" || got.MisskeyToken != "token-marker" ||
		got.Name != "name-marker" || got.AvatarURL == nil || *got.AvatarURL != "avatar-marker" ||
		!got.IsAdmin || !got.IsActive || got.NotifyOnEventDay {
		t.Errorf("user fields mismatch: %+v", got)
	}
	byMisskey, err := repo.FindByMisskeyID("misskey-id-marker", "host-marker.example")
	if err != nil || byMisskey == nil || byMisskey.ID != u.ID {
		t.Fatalf("FindByMisskeyID: %+v %v", byMisskey, err)
	}
	if err := repo.UpdateToken(u.ID, "token-updated"); err != nil {
		t.Fatalf("UpdateToken: %v", err)
	}
	if err := repo.UpdateNotifyOnEventDay(u.ID, true); err != nil {
		t.Fatalf("UpdateNotifyOnEventDay: %v", err)
	}
	after, err := repo.FindByID(u.ID)
	if err != nil || after == nil {
		t.Fatalf("FindByID after update: %v %v", after, err)
	}
	if after.MisskeyToken != "token-updated" || !after.NotifyOnEventDay || after.Name != "name-marker" ||
		after.MisskeyUsername != "username-marker" || after.AvatarURL == nil || *after.AvatarURL != "avatar-marker" {
		t.Errorf("updated user fields mismatch: %+v", after)
	}
	users, total, err := repo.List(1, 10, "username-marker")
	if err != nil || total != 1 || len(users) != 1 {
		t.Fatalf("List = len:%d total:%d err:%v", len(users), total, err)
	}
	if users[0].MisskeyUserID != "misskey-id-marker" || users[0].MisskeyHost != "host-marker.example" ||
		users[0].MisskeyToken != "token-updated" || users[0].Name != "name-marker" ||
		users[0].AvatarURL == nil || *users[0].AvatarURL != "avatar-marker" ||
		!users[0].IsAdmin || !users[0].IsActive || !users[0].NotifyOnEventDay {
		t.Errorf("List row mismatch: %+v", users[0])
	}
}

func TestParticipantAndAvailabilityRepoCharacterization(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "participant-creator")
	member := seedUser(t, db, "participant-member")
	svc := newService(t, db)
	participants := repository.NewParticipantRepo(db)
	availability := repository.NewAvailabilityRepo(db)

	ev, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "availability-event",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{day(2), day(3)},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t"},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create ambiguous: %v", err)
	}

	p := &model.Participant{
		EventID: ev.ID,
		UserID:  member,
		Status:  model.ParticipantStatusDeclined,
		Comment: ptr("comment-marker"),
	}
	if err := participants.Create(p); err != nil {
		t.Fatalf("Participant Create: %v", err)
	}
	gotP, err := participants.FindByEventAndUser(ev.ID, member)
	if err != nil || gotP == nil {
		t.Fatalf("FindByEventAndUser: %+v %v", gotP, err)
	}
	if gotP.Status != model.ParticipantStatusDeclined || gotP.Comment == nil || *gotP.Comment != "comment-marker" {
		t.Errorf("participant mismatch: %+v", gotP)
	}
	if err := participants.UpdateStatus(gotP.ID, model.ParticipantStatusAttending, nil); err != nil {
		t.Fatalf("UpdateStatus preserve comment: %v", err)
	}
	gotP, _ = participants.FindByEventAndUser(ev.ID, member)
	if gotP.Status != model.ParticipantStatusAttending || gotP.Comment == nil || *gotP.Comment != "comment-marker" {
		t.Errorf("UpdateStatus(nil) mismatch: %+v", gotP)
	}
	if err := participants.UpdateStatus(gotP.ID, model.ParticipantStatusPending, ptr("comment-updated")); err != nil {
		t.Fatalf("UpdateStatus update comment: %v", err)
	}
	gotP, _ = participants.FindByEventAndUser(ev.ID, member)
	if gotP.Status != model.ParticipantStatusPending || gotP.Comment == nil || *gotP.Comment != "comment-updated" {
		t.Errorf("UpdateStatus(comment) mismatch: %+v", gotP)
	}
	list, err := participants.ListByEvent(ev.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListByEvent len=%d err=%v", len(list), err)
	}
	withUsers, err := participants.ListByEventWithUsers(ev.ID)
	if err != nil || len(withUsers) != 2 {
		t.Fatalf("ListByEventWithUsers len=%d err=%v", len(withUsers), err)
	}
	statuses, err := participants.ListStatusesByUser(member, []uuid.UUID{ev.ID})
	if err != nil || statuses[ev.ID] != model.ParticipantStatusPending {
		t.Fatalf("ListStatusesByUser = %v err=%v", statuses, err)
	}

	if err := availability.Upsert(ev.ID, member, []string{"o", "x"}); err != nil {
		t.Fatalf("Availability Upsert: %v", err)
	}
	gotA, err := availability.FindByEventAndUser(ev.ID, member)
	if err != nil || gotA == nil {
		t.Fatalf("FindByEventAndUser availability: %+v %v", gotA, err)
	}
	if len(gotA.Marks) != 2 || gotA.Marks[0] != "o" || gotA.Marks[1] != "x" {
		t.Errorf("availability marks = %v", gotA.Marks)
	}
	if err := availability.UpsertWithCandidateCount(ev.ID, member, []string{"t"}); !errors.Is(err, repository.ErrMarksLengthMismatch) {
		t.Errorf("UpsertWithCandidateCount wrong length err=%v, want ErrMarksLengthMismatch", err)
	}
	if err := availability.UpsertWithCandidateCount(ev.ID, member, []string{"t", "o"}); err != nil {
		t.Fatalf("UpsertWithCandidateCount: %v", err)
	}
	listA, err := availability.ListByEvent(ev.ID)
	if err != nil || len(listA) != 2 {
		t.Fatalf("ListByEvent availability len=%d err=%v", len(listA), err)
	}
	if err := availability.DeleteByEventAndUser(ev.ID, member); err != nil {
		t.Fatalf("DeleteByEventAndUser: %v", err)
	}
	if gotA, err := availability.FindByEventAndUser(ev.ID, member); err != nil || gotA != nil {
		t.Errorf("availability not deleted: %+v err=%v", gotA, err)
	}
}

func TestInstanceAndAuditLogAndTokenRepoCharacterization(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	actor := seedUser(t, db, "instance-char-actor")
	instances := repository.NewInstanceRepo(db)
	audit := repository.NewAuditLogRepo(db)
	tokens := repository.NewRefreshTokenRepo(db)
	settings := repository.NewSettingRepo(db)

	allowID := uuid.New()
	allow := &model.InstanceAllow{
		ID:          allowID,
		Host:        "ALLOW-MARKER.EXAMPLE",
		Description: ptr("allow-description"),
		Enabled:     false,
		Protected:   true,
		CreatedBy:   actor,
	}
	if err := instances.Create(allow); err != nil {
		t.Fatalf("Instance Create: %v", err)
	}
	gotAllow, err := instances.FindByID(allow.ID)
	if err != nil || gotAllow == nil {
		t.Fatalf("Instance FindByID: %+v %v", gotAllow, err)
	}
	if gotAllow.Host != "allow-marker.example" || gotAllow.Description == nil || *gotAllow.Description != "allow-description" ||
		gotAllow.Enabled || !gotAllow.Protected || gotAllow.CreatedBy != actor {
		t.Errorf("instance allow mismatch: %+v", gotAllow)
	}
	if err := instances.Update(&model.InstanceAllow{ID: allow.ID, Description: ptr("allow-updated"), Enabled: true}); err != nil {
		t.Fatalf("Instance Update: %v", err)
	}
	gotAllow, _ = instances.FindByID(allow.ID)
	if gotAllow.Description == nil || *gotAllow.Description != "allow-updated" || !gotAllow.Enabled || !gotAllow.Protected {
		t.Errorf("instance Update mismatch: %+v", gotAllow)
	}
	allowed, err := instances.IsHostAllowed("allow-marker.example")
	if err != nil || !allowed {
		t.Errorf("IsHostAllowed=%v err=%v", allowed, err)
	}

	block := &model.InstanceBlock{
		Host:        "BLOCK-MARKER.EXAMPLE",
		Description: ptr("block-description"),
		Enabled:     true,
		CreatedBy:   actor,
	}
	if err := instances.CreateBlock(block); err != nil {
		t.Fatalf("Instance CreateBlock: %v", err)
	}
	gotBlock, err := instances.FindBlockByID(block.ID)
	if err != nil || gotBlock == nil {
		t.Fatalf("FindBlockByID: %+v %v", gotBlock, err)
	}
	if gotBlock.Host != "block-marker.example" || gotBlock.Description == nil || *gotBlock.Description != "block-description" ||
		!gotBlock.Enabled || gotBlock.CreatedBy != actor {
		t.Errorf("instance block mismatch: %+v", gotBlock)
	}
	if err := instances.UpdateBlock(&model.InstanceBlock{ID: block.ID, Description: ptr("block-updated"), Enabled: false}); err != nil {
		t.Fatalf("UpdateBlock: %v", err)
	}
	gotBlock, _ = instances.FindBlockByID(block.ID)
	if gotBlock.Description == nil || *gotBlock.Description != "block-updated" || gotBlock.Enabled {
		t.Errorf("UpdateBlock mismatch: %+v", gotBlock)
	}
	allowList, total, err := instances.List(1, 10)
	if err != nil || total != 1 || len(allowList) != 1 || allowList[0].Description == nil || *allowList[0].Description != "allow-updated" {
		t.Fatalf("Instance List mismatch: len=%d total=%d err=%v", len(allowList), total, err)
	}
	blockList, total, err := instances.ListBlocks(1, 10)
	if err != nil || total != 1 || len(blockList) != 1 || blockList[0].Description == nil || *blockList[0].Description != "block-updated" {
		t.Fatalf("Instance ListBlocks mismatch: len=%d total=%d err=%v", len(blockList), total, err)
	}

	log := &model.AuditLog{
		ActorID:    &actor,
		Action:     "action-marker",
		TargetType: ptr("target-type-marker"),
		TargetID:   ptr(uuid.New()),
		Details:    json.RawMessage(`{"key":"details-marker"}`),
		IPAddress:  ptr("192.0.2.10"),
		UserAgent:  ptr("ua-marker"),
	}
	if err := audit.Create(log); err != nil {
		t.Fatalf("Audit Create: %v", err)
	}
	from := time.Now().Add(-time.Hour)
	to := time.Now().Add(time.Hour)
	logsPage, err := audit.List(model.AuditLogListParams{
		ActorID: &actor, Action: ptr("action-marker"), TargetType: ptr("target-type-marker"),
		From: &from, To: &to, Page: 1, Limit: 10,
	})
	if err != nil || logsPage.TotalCount != 1 || len(logsPage.Logs) != 1 {
		t.Fatalf("Audit List len=%d total=%d err=%v", len(logsPage.Logs), logsPage.TotalCount, err)
	}
	gotLog := logsPage.Logs[0]
	if gotLog.ActorID == nil || *gotLog.ActorID != actor || gotLog.Action != "action-marker" ||
		gotLog.TargetType == nil || *gotLog.TargetType != "target-type-marker" ||
		gotLog.IPAddress == nil || *gotLog.IPAddress != "192.0.2.10" ||
		gotLog.UserAgent == nil || *gotLog.UserAgent != "ua-marker" {
		t.Errorf("Audit List row mismatch: %+v", gotLog)
	}
	var details map[string]string
	if err := json.Unmarshal(gotLog.Details, &details); err != nil || details["key"] != "details-marker" {
		t.Errorf("Audit details = %s err=%v", gotLog.Details, err)
	}
	emptyPage, err := audit.List(model.AuditLogListParams{Action: ptr("not-found"), Page: 1, Limit: 10})
	if err != nil || emptyPage.TotalCount != 0 || len(emptyPage.Logs) != 0 {
		t.Errorf("Audit List empty = len:%d total:%d err:%v", len(emptyPage.Logs), emptyPage.TotalCount, err)
	}

	if err := tokens.Create(actor, "hash-marker", "family-marker", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("RefreshToken Create: %v", err)
	}
	userID, familyID, revoked, err := tokens.FindByHash("hash-marker")
	if err != nil || userID != actor || familyID != "family-marker" || revoked {
		t.Errorf("FindByHash = %v %v %v %v", userID, familyID, revoked, err)
	}
	userID, familyID, ok, err := tokens.Consume("hash-marker")
	if err != nil || !ok || userID != actor || familyID != "family-marker" {
		t.Errorf("Consume = %v %v %v %v", userID, familyID, ok, err)
	}
	_, _, ok, err = tokens.Consume("hash-marker")
	if err != nil || ok {
		t.Errorf("second Consume ok=%v err=%v", ok, err)
	}
	if err := tokens.RevokeAllInFamily("family-marker"); err != nil {
		t.Fatalf("RevokeAllInFamily: %v", err)
	}

	if err := settings.Upsert("marker.key", json.RawMessage(`"value-one"`), actor); err != nil {
		t.Fatalf("Setting Upsert: %v", err)
	}
	gotSetting, err := settings.Get("marker.key")
	if err != nil || gotSetting == nil || string(gotSetting.Value) != `"value-one"` || gotSetting.UpdatedBy == nil || *gotSetting.UpdatedBy != actor {
		t.Fatalf("Setting Get mismatch: %+v err=%v", gotSetting, err)
	}
	if err := settings.Upsert("marker.key", json.RawMessage(`"value-two"`), actor); err != nil {
		t.Fatalf("Setting Upsert update: %v", err)
	}
	gotSetting, _ = settings.Get("marker.key")
	if string(gotSetting.Value) != `"value-two"` {
		t.Errorf("Setting updated value = %s", gotSetting.Value)
	}
	allSettings, err := settings.GetAll()
	if err != nil || len(allSettings) != 1 || allSettings[0].Key != "marker.key" {
		t.Errorf("Setting GetAll = %+v err=%v", allSettings, err)
	}
}
