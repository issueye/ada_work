package tailwind

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func parseTransitionUtility(u string) (utilityResult, bool, error) {
	switch u {
	case "transition", "transition-colors", "transition-opacity", "transition-shadow",
		"transition-transform", "transition-all", "transition-layout",
		"transition-width", "transition-height", "transition-size", "transition-position":
		return utilityResult{transition: &transitionToken{kind: u}}, true, nil
	}

	if strings.HasPrefix(u, "exit-duration-") || strings.HasPrefix(u, "exit-delay-") {
		isDelay := strings.HasPrefix(u, "exit-delay-")
		raw := strings.TrimPrefix(u, "exit-duration-")
		if isDelay {
			raw = strings.TrimPrefix(u, "exit-delay-")
		}
		d, err := parseDurationValue(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		t := &transitionToken{}
		if isDelay {
			t.exitDelay, t.hasExitDelay = d, true
		} else {
			t.exitDuration, t.hasExitDuration = d, true
		}
		return utilityResult{transition: t}, true, nil
	}

	if strings.HasPrefix(u, "exit-ease-") {
		raw := strings.TrimPrefix(u, "exit-ease-")
		switch raw {
		case "linear", "in", "out", "in-out":
			return utilityResult{transition: &transitionToken{exitEase: raw}}, true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown exit easing class %q", u)
	}

	if strings.HasPrefix(u, "duration-") || strings.HasPrefix(u, "delay-") {
		isDelay := strings.HasPrefix(u, "delay-")
		raw := strings.TrimPrefix(u, "duration-")
		if isDelay {
			raw = strings.TrimPrefix(u, "delay-")
		}
		d, err := parseDurationValue(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		t := &transitionToken{}
		if isDelay {
			t.delay, t.hasDelay = d, true
		} else {
			t.duration, t.hasDuration = d, true
		}
		return utilityResult{transition: t}, true, nil
	}

	if strings.HasPrefix(u, "ease-") {
		raw := strings.TrimPrefix(u, "ease-")
		switch raw {
		case "linear", "in", "out", "in-out":
			return utilityResult{transition: &transitionToken{ease: raw}}, true, nil
		case "smooth", "snappy", "bouncy":
			return utilityResult{transition: &transitionToken{ease: "spring-" + raw}}, true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown easing class %q", u)
	}

	if strings.HasPrefix(u, "spring-") {
		raw := strings.TrimPrefix(u, "spring-")
		switch raw {
		case "smooth", "snappy", "bouncy":
			return utilityResult{transition: &transitionToken{ease: "spring-" + raw}}, true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown spring class %q", u)
	}

	return utilityResult{}, false, nil
}

func parseDurationValue(raw string) (time.Duration, error) {
	if inner, ok := bracketValue(raw); ok {
		s := strings.TrimSpace(inner)
		switch {
		case strings.HasSuffix(s, "ms"):
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "ms")), 64)
			if err != nil || v < 0 {
				return 0, fmt.Errorf("invalid duration %q", "["+raw+"]")
			}
			return time.Duration(v * float64(time.Millisecond)), nil
		case strings.HasSuffix(s, "s"):
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "s")), 64)
			if err != nil || v < 0 {
				return 0, fmt.Errorf("invalid duration %q", "["+raw+"]")
			}
			return time.Duration(v * float64(time.Second)), nil
		default:
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v < 0 {
				return 0, fmt.Errorf("invalid duration %q", "["+raw+"]")
			}
			return time.Duration(v * float64(time.Millisecond)), nil
		}
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms < 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	return time.Duration(ms) * time.Millisecond, nil
}
