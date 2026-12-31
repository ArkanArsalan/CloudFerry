package rclonecmd

// systemIgnores are the files that Windows and its programs keep in folders.
// They are never synced, in any spelling: rclone's filters tell capital letters
// apart, so each letter is a class of its own.
var systemIgnores = []string{
	"[Nn][Tt][Uu][Ss][Ee][Rr].[Dd][Aa][Tt]*", // the user's registry and its logs
	"[Nn][Tt][Uu][Ss][Ee][Rr].[Ii][Nn][Ii]",
	"[Nn][Tt][Uu][Ss][Ee][Rr].[Pp][Oo][Ll]", // the user's policy
	"[Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]",
	"[Tt][Hh][Uu][Mm][Bb][Ss].[Dd][Bb]",
	"~$*", // the owner file of an open Office document
}
