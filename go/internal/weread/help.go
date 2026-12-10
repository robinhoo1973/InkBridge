package weread

import we "github.com/robinhoo1973/go-weread"

// APIHelp is the canonical WeRead API/Skill setup text.
const APIHelp = we.APIHelp

// APIDisabled reports whether login output indicates the WeRead API/Skill is
// not enabled.
func APIDisabled(text string) bool { return we.APIDisabled(text) }

// LoginFailureHelp appends APIHelp when the failure is an API-disabled error.
func LoginFailureHelp(detail string) string { return we.LoginFailureHelp(detail) }
