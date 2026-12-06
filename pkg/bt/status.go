// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import "strconv"

// Status is the result returned by a behavior tree node after being ticked.
type Status int8

const (
	// Running means the node is in progress and should be ticked again next frame.
	Running Status = iota
	// Success means the node completed successfully.
	Success
	// Failure means the node could not complete its goal.
	Failure
)

// Statuses lists every defined status in declaration order.
func Statuses() []Status {
	return []Status{Running, Success, Failure}
}

// String returns the status's stable wire name.
func (status Status) String() string {
	switch status {
	case Running:
		return "running"
	case Success:
		return "success"
	case Failure:
		return "failure"
	default:
		return "Status(" + strconv.FormatInt(int64(status), 10) + ")"
	}
}

// ParseStatus parses a wire status name ("running", "success", or "failure").
func ParseStatus(text string) (Status, bool) {
	switch text {
	case "running":
		return Running, true
	case "success":
		return Success, true
	case "failure":
		return Failure, true
	default:
		return Failure, false
	}
}
