//go:build !windows

package units

// textNeedsFolderMode refuses a home folder of a pair that syncs as a whole.
const textNeedsFolderMode = "this pair syncs as a whole: enable folder mode first (\"cloudferry folders enable <pair>\"), then switch the home folder on. Nothing was migrated"

// HomeName is how a message names a folder of the home folder.
func HomeName(folder string) string { return "~/" + folder }
