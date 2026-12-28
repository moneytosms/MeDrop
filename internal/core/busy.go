package core

import "sync"

var busy struct {
	sync.Mutex
	transfers int
	report    func(bool)
}

// SetBusyReporter tells the host when transfers start and when the last one
// ends, so a phone can stay awake meanwhile. report must return at once.
func SetBusyReporter(report func(bool)) {
	busy.Lock()
	defer busy.Unlock()
	busy.report = report
	if report != nil {
		report(busy.transfers > 0)
	}
}

// transferRunning counts one transfer until the returned function is called.
func transferRunning() func() {
	count := func(by int) {
		busy.Lock()
		defer busy.Unlock()
		was := busy.transfers > 0
		busy.transfers += by
		if now := busy.transfers > 0; now != was && busy.report != nil {
			busy.report(now)
		}
	}
	count(1)
	return func() { count(-1) }
}
