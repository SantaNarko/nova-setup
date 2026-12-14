//go:build !windows

package main

import "fmt"

// Nova Setup installs Windows apps; on other systems it only explains that.
func main() { fmt.Println("Nova Setup runs on Windows.") }
