//go:build !windows

package desktop

// Open hands a file to the program the system has for it.
func Open(path string) error {
	cmd, err := OpenCommand(path)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // explorer.exe reports failure even when it worked
	return nil
}
