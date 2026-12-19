package kb

import (
	"os"

	"golang.org/x/sys/windows"
)

func openAgentNoteFile(dir *os.Root, name string) (*os.File, error) {
	return dir.Open(name)
}

func singleAgentNoteLink(file *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info)
	return err == nil && info.NumberOfLinks == 1
}
