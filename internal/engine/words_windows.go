package engine

// Program is the installed program as typed into PowerShell: the setup does not
// put it on the PATH, and PowerShell does not expand %LOCALAPPDATA%.
const Program = `& "$env:LOCALAPPDATA\Programs\CloudFerry\cloudferry.exe"`

// Texts that name parts of the system; words_other.go has the others.
const (
	RemedyPair = "give the pair a new name in the config file, then type in PowerShell: " + Program + " link <the new name> (this deletes nothing). " +
		"Then type: " + Program + " service stop, and open CloudFerry"
	remedyEither = "switch the folder off and on again; a pair without folder switches needs a new name in the config file, " +
		"then type in PowerShell: " + Program + " link <the new name>"
)
