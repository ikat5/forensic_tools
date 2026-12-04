#!/bin/sh
# An upgrade runs this script too, with "upgrade" as the argument.
if [ "$1" = remove ]; then
	echo "Files Recovery is removed. The virtual disk of each user stays in ~/.local/share/files-recovery."
	echo "Delete that folder and ~/.config/files-recovery if you do not need them any more."
fi
