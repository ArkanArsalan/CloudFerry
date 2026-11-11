// Package engine defines the Engine interface, its request and result types, and a fake implementation for tests. It must not know about concrete cloud providers, the CLI, or any particular subprocess such as rclone; implementations live in subpackages.
package engine
