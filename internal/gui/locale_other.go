//go:build (!darwin && !windows) || (darwin && (!cgo || nogui))

package gui

func detectSystemLocale() string { return "" }
