package commandoutput

import "os"

func outputHelperProgram() (string, error) { return os.Executable() }

func outputProcessAttributes(input, status, target *os.File) *os.ProcAttr {
	return &os.ProcAttr{
		Env:   []string{},
		Files: []*os.File{input, target, status},
	}
}

func outputHelperFiles() (func([]byte) error, *os.File) {
	return func(raw []byte) error {
		_, err := os.Stdout.Write(raw)
		return err
	}, os.Stderr
}
