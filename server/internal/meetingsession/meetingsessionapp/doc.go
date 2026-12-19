// Package meetingsessionapp is the resident, settings-backed book for the meetingsession core: it holds the hot
// turn, Just-me and guest marks behind one mutex, injects the clock and the host machine policy, loads the three
// legacy settings keys once and persists them in their exact JSON shape. The pure rules live in
// internal/meetingsession; this package only loads, locks, clocks and saves, and converts through
// meetingsessionadapt. It is the seam PR-B3-2 reads in process.
//
//persona:layer application
package meetingsessionapp
