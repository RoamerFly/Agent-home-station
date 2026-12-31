package admin

import "time"

// Keep a calendar date reserved after an edit, including an edit to a later
// time today. A different login or AI revision has its own encrypted queue.
func (t *scheduledText) nextDaily(q scheduledQueue, after time.Time) error {
	for {
		due, err := t.Reminder.Daily.nextFor(after, t.ID)
		if err != nil {
			return err
		}
		t.Reminder.Due, t.Next = due.UTC(), due.UTC()
		slot, err := t.dailySlot()
		if err != nil {
			return err
		}
		if _, ok := q.Items[slot.ID]; !ok {
			return nil
		}
		after = due
	}
}

func (t scheduledText) dailySlot() (*dailyReminderOccurrence, error) {
	slot, e := t.Reminder.Daily.occurrence(agentTask{ID: t.ID, Reminder: &t.Reminder})
	if e != nil {
		return nil, e
	}
	slot.ID = "linked-" + slot.ID
	return slot, nil
}

// Persist the next date and this date's independent delivery in one write.
// Only the child enters the one-shot submission and receipt state machine.
func (s *stationSchedule) advanceDaily(t scheduledText, started, now time.Time) error {
	s.m.remindersMu.Lock()
	defer s.m.remindersMu.Unlock()
	q, err := s.load()
	if err != nil {
		return err
	}
	current, ok := q.Items[t.ID]
	if !ok || current.State != "waiting" || !current.Updated.Equal(t.Updated) || current.Reminder.Daily == nil || now.Before(current.Reminder.Due) {
		return errScheduleChanged
	}
	t = current
	slot, err := t.dailySlot()
	if err != nil {
		return err
	}
	_, exists := q.Items[slot.ID]
	t.LastResult = "错过本次时段，已安排下一次，未补发"
	if !exists && !t.Reminder.Due.Before(started) && now.Before(slot.ExpiresAt) {
		child := scheduledText{ID: slot.ID, Occurrence: slot, Updated: now, Title: t.Title, Origin: t.Origin, State: "waiting", Next: t.Reminder.Due,
			Reminder: reminderSpec{Due: t.Reminder.Due, Target: t.Reminder.Target, Kind: t.Reminder.Kind, Text: t.Reminder.Text}}
		q.Items[child.ID] = child
		t.Reminder.FollowUpTaskID = child.ID
		t.LastResult = ""
	}
	if err := t.nextDaily(q, now); err != nil {
		return err
	}
	t.Updated = now
	return s.save(q, t)
}
