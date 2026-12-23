package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/schedule"
)

// meanwhile is a request body that does something else before it is read: what happens to a record
// between the moment a handler finds it and the moment it changes it.
type meanwhile struct {
	io.Reader
	do func()
}

func (m *meanwhile) Read(p []byte) (int, error) {
	if m.do != nil {
		m.do()
		m.do = nil
	}
	return m.Reader.Read(p)
}

// TestEditingATaskKeepsWhatHappenedMeanwhile: a task that fired, or was deleted, while a change to it
// was on its way.
func TestEditingATaskKeepsWhatHappenedMeanwhile(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	withSchedules(t, srv, time.Minute)
	id := createSchedule(t, srv, `{"title":"t","task":"x","every":"30m"}`)
	patch := func(do func()) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPatch, srv.BaseURL()+"/v1/schedules/"+id,
			&meanwhile{Reader: strings.NewReader(`{"title":"renamed"}`), do: do})
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}

	fired := time.Now()
	w := patch(func() {
		_, _ = srv.schedules.Update(id, func(rec *schedule.Schedule) { rec.LastRun, rec.RunCount = fired, 7 })
	})
	rec := loadSchedule(t, srv, id)
	if w.Code != http.StatusOK || rec.Title != "renamed" || !rec.LastRun.Equal(fired) || rec.RunCount != 7 {
		t.Fatalf("%d, the record is %+v", w.Code, rec)
	}
	if !strings.Contains(w.Body.String(), `"run_count":7`) {
		t.Errorf("the answer is an older record: %s", w.Body)
	}

	w = patch(func() { _ = srv.schedules.Delete(id) })
	if gone, err := srv.schedules.Load(id); w.Code != http.StatusNotFound || gone != nil || err != nil {
		t.Fatalf("%d, a deleted task came back: %+v (%v)", w.Code, gone, err)
	}
}
