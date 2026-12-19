// Package pushgrade holds the pure rules that decide how loudly an assistant tool may reach the owner: what a
// notify_user call means before any device is touched, and which hub answers count as the hub deliberately suppressing
// that exact notice. The assistant root keeps only the calls that send; the judgments live here so a change to them
// pays for this small package instead of the root's single test binary.
//
//persona:layer library
package pushgrade
