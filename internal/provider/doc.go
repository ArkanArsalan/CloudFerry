// Package provider defines the Provider interface and registry that describe a cloud backend and how to reach it. It must not know about the syncer (scheduling, pair state), the file system watcher or any operating system integration, and it reaches the cloud only through the Engine interface.
package provider
