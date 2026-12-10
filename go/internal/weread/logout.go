package weread

import (
	"os"

	we "github.com/robinhoo1973/go-weread"
)

// ClearCredentials removes the native go-weread credential file. The app also
// writes a logout marker so legacy E-Ink credentials cannot auto-login again.
func ClearCredentials() {
	_ = os.Remove(we.CredentialsPath())
}
