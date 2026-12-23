package tui

import (
	"fmt"
	"strings"
)

const shortcutsTitle = "Shortcuts"

type shortcutSection struct {
	name    string
	actions []string
}

var primaryShortcuts = []shortcutSection{
	{"SHARE", []string{"p Devices", "f Send file / folder", "M Send text / clipboard", "V Send to selected devices"}},
	{"RECEIVE", []string{"i Inbox", "N Native incoming requests", "L Receive a clipboard offer", "U Receive PNG / file reference"}},
	{"MANAGE", []string{"P Pair device", "T Trust", "G Favorites/groups", "n Networks"}},
	{"ACTIVITY", []string{"q Queue", "J Recent transfers", "S Settings"}},
}

var allShortcuts = []shortcutSection{
	{"SHARE", []string{"p Devices", "f Send file / folder", "M Send text / clipboard", "V Send to selected devices", "X Browser share"}},
	{"RECEIVE", []string{"i Inbox", "I Inbox details", "L Receive a clipboard offer", "U Receive PNG / file reference", "O Check a pending clipboard offer", "F File requests", "N Native incoming requests", "Z Archived inbox", "E App inbox"}},
	{"DEVICES", []string{"P Pair device", "T Trust", "K Inspect pairing card", "Y Create private pairing offer", "B Browse LAN hints", "G Favorites/groups"}},
	{"ACTIVITY & SETTINGS", []string{"q Queue", "Q Queue actions", "J Recent transfers", "g Sync overview", "H Clipboard history", "C Clipboard policy", "n Networks", "S Settings", "s Status"}},
}

func (m screen) displayWidth() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

// wrapMenuText preserves all visible words at narrow widths. Peer names are
// already Go-quoted before entering this helper. A long quoted token may need
// a hard split, but never introduces a terminal escape or control character.
func (m screen) wrapMenuText(s string) []string {
	var rows []string
	width := m.displayWidth()
	if s == "" {
		return []string{""}
	}
	for s != "" {
		prefix := m.fit(s)
		if prefix == "" {
			// Even an extremely narrow terminal must make progress.
			_, tail, _ := strings.Cut(s, " ")
			if tail == s || tail == "" {
				return append(rows, "?")
			}
			s = tail
			continue
		}
		if len(prefix) == len(s) {
			return append(rows, prefix)
		}
		if at := strings.LastIndexByte(prefix, ' '); at > 0 && at > width/2 {
			prefix = prefix[:at]
		}
		rows = append(rows, prefix)
		s = strings.TrimLeft(s[len(prefix):], " ")
	}
	return rows
}

func (m screen) menuRows() []string {
	sections := primaryShortcuts
	if m.title == shortcutsTitle {
		sections = allShortcuts
	}
	width := m.displayWidth()
	var rows []string
	if m.title == "Overview" && m.body != "" && m.body != "Choose a view." && m.body != "Choose a device to share with." {
		// Preserve safety notices returned to Overview, including pending
		// cancellation warnings, without allowing a long notice to hide
		// the fixed navigation footer on a short terminal.
		rows = append(rows, m.wrapMenuText(m.body)...)
		rows = append(rows, "")
	}
	if width >= 76 {
		column := width / 2
		for i := 0; i < len(sections); i += 2 {
			left := sections[i]
			var right shortcutSection
			if i+1 < len(sections) {
				right = sections[i+1]
			}
			rows = append(rows, fmt.Sprintf("%-*s%s", column, left.name, right.name))
			for j := 0; j < max(len(left.actions), len(right.actions)); j++ {
				a, b := "", ""
				if j < len(left.actions) {
					a = left.actions[j]
				}
				if j < len(right.actions) {
					b = right.actions[j]
				}
				rows = append(rows, strings.TrimRight(fmt.Sprintf("%-*s%s", column, a, b), " "))
			}
			if i+2 < len(sections) {
				rows = append(rows, "")
			}
		}
	} else {
		for i, section := range sections {
			if i > 0 {
				rows = append(rows, "")
			}
			rows = append(rows, m.wrapMenuText(section.name)...)
			for _, action := range section.actions {
				rows = append(rows, m.wrapMenuText(action)...)
			}
		}
	}
	return rows
}

func (m screen) menuFooter() []string {
	// Only the guide exposes Escape as back; on the overview it retains the
	// established quit behavior.
	if m.title == shortcutsTitle {
		return m.wrapMenuText("j/k Scroll  esc Back  x Quit")
	}
	return m.wrapMenuText("? All shortcuts  j/k Scroll  x Quit")
}

func (m screen) menuIntro() []string {
	if m.title == shortcutsTitle {
		return []string{"Keyboard guide"}
	}
	return []string{"Share between your devices"}
}

func (m screen) menuVisibleRows() int {
	if m.height <= 0 {
		return len(m.menuRows())
	}
	return max(1, m.height-3-len(m.menuIntro())-len(m.menuFooter()))
}

func (m screen) menuMaxOffset() int {
	return max(0, len(m.menuRows())-m.menuVisibleRows())
}

// Keep the active screen name visible even when there is no room for a
// breadcrumb. On a normal terminal the breadcrumb provides orientation.
func (m screen) polishedHeader() string {
	header := productDisplayName + "  /  " + m.title
	if m.fit(header) != header {
		header = m.title
	}
	return m.accent(m.fit(header))
}

func (m screen) menuView() string {
	var w strings.Builder
	line := func(s string) { fmt.Fprintln(&w, m.fit(s)) }
	fmt.Fprintln(&w, m.polishedHeader())
	for _, intro := range m.menuIntro() {
		line(intro)
	}
	line(strings.Repeat("-", min(64, m.displayWidth())))
	rows := m.menuRows()
	start := min(max(m.page, 0), m.menuMaxOffset())
	end := min(len(rows), start+m.menuVisibleRows())
	for _, row := range rows[start:end] {
		if row == strings.ToUpper(row) && row != "" {
			fmt.Fprintln(&w, m.accent(m.fit(row)))
		} else {
			line(row)
		}
	}
	if end-start < len(rows) {
		line(fmt.Sprintf("%d-%d of %d rows", start+1, end, len(rows)))
	} else {
		line("")
	}
	for _, hint := range m.menuFooter() {
		line(hint)
	}
	return strings.TrimSuffix(w.String(), "\n")
}

func (m screen) devicePickerView() string {
	var w strings.Builder
	line := func(s string) { fmt.Fprintln(&w, m.fit(s)) }
	fmt.Fprintln(&w, m.polishedHeader())
	choices := m.visibleChoices()
	if m.mode == "choose peer" {
		line(m.ellipsize(fmt.Sprintf("Send %q", m.path)))
	}
	if m.displayWidth() < 42 {
		line("Trusted destinations")
		line("Reachability not checked")
	} else {
		line("Trusted  |  reachability not checked")
	}
	if m.body != "" {
		for _, row := range m.wrapMenuText(m.body) {
			line(row)
		}
	}
	if m.mode == "devices" && (m.deviceQuery != "" || m.deviceSearch) {
		line(m.ellipsize(fmt.Sprintf("Search: %q", m.deviceQuery)))
		if len(choices) == 0 && m.body == "" {
			line("No devices match.")
		}
	}
	hints := []string{"enter open device", "/ search devices  B Browse LAN hints", "P Pair  r Refresh", "j/k navigate  esc back"}
	if m.displayWidth() < 42 {
		hints = []string{"enter Open  / Search", "B LAN hints  P Pair", "r Refresh  j/k Move", "esc Back"}
	}
	if m.mode == "choose peer" {
		hints = []string{"enter send to selected peer", "j/k navigate  esc back"}
	} else if m.deviceSearch {
		hints = []string{"enter apply  esc clear"}
	}
	var footer []string
	for _, hint := range hints {
		footer = append(footer, m.wrapMenuText(hint)...)
	}
	if len(choices) != 0 {
		rows := min(14, len(choices))
		if m.height > 0 {
			rows = min(rows, max(1, m.height-strings.Count(w.String(), "\n")-len(footer)-1))
		}
		page := max(0, min(len(choices)-1, m.page))
		base := page / rows * rows
		end := min(len(choices), base+rows)
		for i := base; i < end; i++ {
			label := fmt.Sprintf("%q", choices[i].Label)
			if i == page {
				fmt.Fprintln(&w, m.accent(m.ellipsize("> "+label)))
			} else {
				line(m.ellipsize("  " + label))
			}
		}
		line(fmt.Sprintf("%d of %d destinations", page+1, len(choices)))
	}
	for _, hint := range footer {
		line(hint)
	}
	return strings.TrimSuffix(w.String(), "\n")
}

// ellipsize only modifies the display value; the selected choice remains
// the original alias and saved fingerprint. The details view can show a long
// name in full, scrolling without changing that target.
func (m screen) ellipsize(s string) string {
	prefix := m.fit(s)
	if prefix == s || m.displayWidth() < 5 {
		return prefix
	}
	narrow := m
	narrow.width = m.displayWidth() - 3
	return narrow.fit(s) + "..."
}

func (m screen) selectedDeviceRows() []string {
	// Preserve every byte of the quoted representation, including repeated
	// spaces. Quoting neutralizes terminal escape sequences and controls.
	name := "> " + fmt.Sprintf("%q", m.target.Label)
	var rows []string
	for name != "" {
		prefix := m.fit(name)
		if prefix == "" {
			// A Unicode glyph may not fit in a one-column viewport.
			// The regular view remains available after resizing.
			rows = append(rows, "?")
			break
		}
		rows = append(rows, prefix)
		name = name[len(prefix):]
	}
	if m.body != "" {
		rows = append(rows, m.wrapMenuText(m.body)...)
	}
	return rows
}

func (m screen) selectedDeviceStatus() []string {
	if m.target.Pin == "" {
		return m.wrapMenuText("No saved identity; refresh.")
	}
	if m.displayWidth() < 42 {
		return m.wrapMenuText("Trusted | Reachability not checked")
	}
	return []string{"Trusted  |  reachability not checked"}
}
func (m screen) selectedDeviceActions() []string {
	actions := []string{"f  Send a file or folder", "M  Send text / clipboard", "i  Inbox (all devices)", "T  Receive permissions", "esc  Back to devices"}
	if m.displayWidth() < 42 {
		actions = []string{"f File / folder", "M Text / clipboard", "i Inbox (all devices)", "T Receive permissions", "esc Back to devices"}
	}
	var result []string
	for _, action := range actions {
		result = append(result, m.wrapMenuText(action)...)
	}
	return result
}

func (m screen) selectedDeviceVisibleRows() int {
	if m.height <= 0 {
		return len(m.selectedDeviceRows())
	}
	return max(1, m.height-2-len(m.selectedDeviceStatus())-len(m.selectedDeviceActions()))
}

func (m screen) selectedDeviceMaxOffset() int {
	return max(0, len(m.selectedDeviceRows())-m.selectedDeviceVisibleRows())
}

func (m screen) selectedDeviceView() string {
	var w strings.Builder
	line := func(s string) { fmt.Fprintln(&w, m.fit(s)) }
	fmt.Fprintln(&w, m.polishedHeader())
	for _, status := range m.selectedDeviceStatus() {
		line(status)
	}
	rows := m.selectedDeviceRows()
	start := min(max(0, m.page), m.selectedDeviceMaxOffset())
	end := min(len(rows), start+m.selectedDeviceVisibleRows())
	for _, row := range rows[start:end] {
		fmt.Fprintln(&w, m.accent(m.fit(row)))
	}
	if end-start < len(rows) {
		line("j/k Scroll details")
	} else {
		line("")
	}
	for _, action := range m.selectedDeviceActions() {
		line(action)
	}
	return strings.TrimSuffix(w.String(), "\n")
}
