// Package sysinfo provides cross-platform process-tree RSS measurement and safe
// desktop helpers for opening folders or allow-listed external URLs.
package sysinfo

import "runtime"

// ProcessTreeRSS returns the resident memory of the current process and all of
// its descendants (including WebView renderer processes) in bytes.
// When OS inspection fails, it falls back to Go runtime MemStats.Sys.
func ProcessTreeRSS() uint64 {
	if rss, ok := processTreeRSS(); ok && rss > 0 {
		return rss
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}

func collectDescendants(root int, children map[int][]int) []int {
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if !seen[ch] {
				seen[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	out := make([]int, 0, len(seen))
	for pid := range seen {
		out = append(out, pid)
	}
	return out
}
