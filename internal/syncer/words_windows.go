package syncer

import "github.com/ArkanArsalan/CloudFerry/internal/engine"

// Texts that name parts of the system; words_other.go has the others.
const (
	textUnlinked = "not linked yet: set it up in the CloudFerry app"
	// restartHow follows "restart CloudFerry": opening the app again does not
	// restart the background program.
	restartHow = " (sign out of Windows and in again)"
)

func textLinkAgain(pair string) string {
	return "type in PowerShell: " + engine.Program + " link " + pair
}
