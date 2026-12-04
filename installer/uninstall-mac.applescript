-- "Uninstall ClipSync" app, shipped in the DMG. The work is done by
-- uninstall.sh in this app's Resources folder.
on run
	try
		display dialog "Remove ClipSync and everything it stored from this Mac?" & return & return & ¬
			"This quits ClipSync and removes the app, its login item, and its settings, secret and log." ¬
			buttons {"Cancel", "Uninstall"} default button "Uninstall" cancel button "Cancel" ¬
			with title "Uninstall ClipSync" with icon caution
	on error number -128
		return
	end try
	do shell script "/bin/sh " & quoted form of (POSIX path of (path to resource "uninstall.sh"))
	display dialog "ClipSync has been removed from this Mac." buttons {"OK"} default button "OK" ¬
		with title "Uninstall ClipSync" with icon note
end run
