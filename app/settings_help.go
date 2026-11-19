package main

// The settings panel's explanations (M157-U4, contract §2.6), and where their
// words now live (M169-U5).
//
// Every field gets one line under it saying what it is for and what happens when
// it is wrong. The line is a *sibling* Text under the field, never a tooltip, a
// popover or anything absolutely positioned: the contract forbids floating hints
// (and a tooltip is unreadable on a touch screen anyway), so a person reading
// the form reads the explanation as part of the form.
//
// The words themselves are app/copy.go's, filled from internal/i18n's catalogs —
// U5's job was to turn this file's constants into a table, and copy.go is that
// table. What stays here is the part that is not a word:
//
//	settingsHelpLines  every explanation line, in the order the panel shows them
//	                   (the test that asks "does every field have a line?" walks
//	                   this list against the field rows)
//
// A line is named after the field it belongs to, so a missing one is visible as
// a gap in the list rather than as a field that quietly lost its sentence.

// settingsHelpLine is one field's explanation: the key its words come from, and
// the name the panel's layout uses for the field it explains.
type settingsHelpLine struct {
	// field is the label the row shows, so a test can find the row and check the
	// line is under it.
	field string
	// help is the sentence.
	help string
}

// settingsHelpLines is every explanation line the panel shows, in screen order.
//
// The two password fields share a line (the account pair is one login, and two
// sentences about it would be noise), which is why hermesPassLabel is absent:
// its explanation is helpHermesAccount, under the username above it.
func settingsHelpLines() []settingsHelpLine {
	return []settingsHelpLine{
		{field: hermesURLLabel, help: helpHermesURL},
		{field: hermesTokenLabel, help: helpHermesToken},
		// The account pair's line belongs to the login, not to one of its two
		// fields: it sits under the username, and the password below it has no
		// second sentence (two about one login would be noise).
		{field: hermesUserLabel, help: helpHermesAccount},
		{field: hubURLLabel, help: helpHubURL},
		{field: hubTokenLabel, help: helpHubToken},
	}
}

// settingsHelpFor is the sentence under a field, or "" when that field's row
// carries no line of its own (see the password note above).
func settingsHelpFor(label string) string {
	for _, line := range settingsHelpLines() {
		if line.field == label {
			return line.help
		}
	}
	return ""
}
