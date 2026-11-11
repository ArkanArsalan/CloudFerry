// Package trash implements the local trash that holds files a sync removes or overwrites locally, including its index, restore and retention purge. It must not know about cloud providers or sync scheduling, and every path it touches must resolve inside its own root.
package trash
