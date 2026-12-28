package tailwind

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Property is a paint-time channel an animation can drive.
type Property uint8

const (
	// PropertyX translates the element horizontally by Value DIPs.
	PropertyX Property = iota + 1
	// PropertyY translates the element vertically by Value DIPs.
	PropertyY
	// PropertyScale scales the element by Value, where 1 is its laid-out size.
	PropertyScale
	// PropertyRotate turns the element clockwise by Value degrees.
	PropertyRotate
	// PropertyOpacity multiplies the element's opacity by Value (0..1).
	PropertyOpacity
)

// Keyframe is one stop of an animation track. At is a fraction of the
// animation's Duration in 0..1; Ease shapes the segment arriving at this
// stop (nil means linear).
type Keyframe struct {
	At    float32
	Value float32
	Ease  ui.Easing
}

// Track is one animated Property and its keyframes.
type Track struct {
	Property  Property
	Keyframes []Keyframe
}

// Animation describes one named animate-* animation. It is resolved from
// Theme.Animations when Animate or ParseAnimation applies it; the stateful
// MyGo animated values are created per element at that point.
type Animation struct {
	Duration    time.Duration
	Tracks      []Track
	Repeat      int // 0 plays once; ui.RepeatForever loops
	Alternate   bool
	Delay       time.Duration
	RepeatDelay time.Duration
}

func (a Animation) validate() error {
	if a.Duration <= 0 {
		return fmt.Errorf("duration must be positive")
	}
	if a.Repeat < 0 && a.Repeat != ui.RepeatForever {
		return fmt.Errorf("repeat must be 0 or more, or ui.RepeatForever")
	}
	if a.Delay < 0 {
		return fmt.Errorf("delay must not be negative")
	}
	if a.RepeatDelay < 0 {
		return fmt.Errorf("repeat delay must not be negative")
	}
	if len(a.Tracks) == 0 {
		return fmt.Errorf("animation needs at least one track")
	}
	seen := make(map[Property]bool, len(a.Tracks))
	for i, track := range a.Tracks {
		if !track.Property.valid() {
			return fmt.Errorf("track %d has invalid property %d", i, track.Property)
		}
		if seen[track.Property] {
			return fmt.Errorf("property %q is animated more than once", track.Property)
		}
		seen[track.Property] = true
		if len(track.Keyframes) < 2 {
			return fmt.Errorf("%s track needs at least two keyframes", track.Property)
		}
		for j, kf := range track.Keyframes {
			if !finite(kf.At) || kf.At < 0 || kf.At > 1 {
				return fmt.Errorf("%s keyframe %d: At must be between 0 and 1", track.Property, j)
			}
			if !finite(kf.Value) {
				return fmt.Errorf("%s keyframe %d: Value must be finite", track.Property, j)
			}
			if j == 0 {
				if kf.At != 0 {
					return fmt.Errorf("%s track: first keyframe must be at 0", track.Property)
				}
				continue
			}
			if kf.At <= track.Keyframes[j-1].At {
				return fmt.Errorf("%s keyframe %d: At must increase", track.Property, j)
			}
		}
		if track.Property == PropertyOpacity {
			for j, kf := range track.Keyframes {
				if kf.Value < 0 || kf.Value > 1 {
					return fmt.Errorf("opacity keyframe %d: Value must be between 0 and 1", j)
				}
			}
		}
	}
	return nil
}

func (p Property) valid() bool {
	return p >= PropertyX && p <= PropertyOpacity
}

func (p Property) String() string {
	switch p {
	case PropertyX:
		return "X"
	case PropertyY:
		return "Y"
	case PropertyScale:
		return "scale"
	case PropertyRotate:
		return "rotate"
	case PropertyOpacity:
		return "opacity"
	default:
		return fmt.Sprintf("property(%d)", uint8(p))
	}
}

func finite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func defaultAnimations() map[string]Animation {
	const forever = ui.RepeatForever
	pingEase := ui.CubicBezier(0, 0, 0.2, 1)
	pulseEase := ui.CubicBezier(0.4, 0, 0.6, 1)
	return map[string]Animation{
		"spin": {
			Duration: time.Second,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyRotate,
				Keyframes: []Keyframe{
					{At: 0, Value: 0},
					{At: 1, Value: 360},
				},
			}},
		},
		"ping": {
			Duration: time.Second,
			Repeat:   forever,
			Tracks: []Track{
				{
					Property: PropertyScale,
					Keyframes: []Keyframe{
						{At: 0, Value: 1},
						{At: 0.75, Value: 2, Ease: pingEase},
						{At: 1, Value: 1, Ease: pingEase},
					},
				},
				{
					Property: PropertyOpacity,
					Keyframes: []Keyframe{
						{At: 0, Value: 1},
						{At: 0.75, Value: 0, Ease: pingEase},
						{At: 1, Value: 0, Ease: pingEase},
					},
				},
			},
		},
		"pulse": {
			Duration: 2 * time.Second,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyOpacity,
				Keyframes: []Keyframe{
					{At: 0, Value: 1},
					{At: 0.5, Value: 0.5, Ease: pulseEase},
					{At: 1, Value: 1, Ease: pulseEase},
				},
			}},
		},
		"bounce": {
			Duration: time.Second,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyY,
				Keyframes: []Keyframe{
					{At: 0, Value: 0},
					{At: 0.35, Value: -10, Ease: ui.EaseOut},
					{At: 0.6, Value: 0, Ease: ui.EaseIn},
					{At: 0.8, Value: -5, Ease: ui.EaseOut},
					{At: 1, Value: 0, Ease: ui.EaseIn},
				},
			}},
		},
		"float": {
			Duration: 2600 * time.Millisecond,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyY,
				Keyframes: []Keyframe{
					{At: 0, Value: 0},
					{At: 0.25, Value: -4, Ease: ui.EaseInOut},
					{At: 0.5, Value: 0, Ease: ui.EaseInOut},
					{At: 0.75, Value: 4, Ease: ui.EaseInOut},
					{At: 1, Value: 0, Ease: ui.EaseInOut},
				},
			}},
		},
		"wiggle": {
			Duration: 1200 * time.Millisecond,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyRotate,
				Keyframes: []Keyframe{
					{At: 0, Value: 0},
					{At: 0.25, Value: 3, Ease: ui.EaseInOut},
					{At: 0.5, Value: 0, Ease: ui.EaseInOut},
					{At: 0.75, Value: -3, Ease: ui.EaseInOut},
					{At: 1, Value: 0, Ease: ui.EaseInOut},
				},
			}},
		},
		"heartbeat": {
			Duration: 1200 * time.Millisecond,
			Repeat:   forever,
			Tracks: []Track{{
				Property: PropertyScale,
				Keyframes: []Keyframe{
					{At: 0, Value: 1},
					{At: 0.15, Value: 1.25, Ease: ui.EaseOut},
					{At: 0.3, Value: 1, Ease: ui.EaseInOut},
					{At: 0.45, Value: 1.18, Ease: ui.EaseOut},
					{At: 0.6, Value: 1, Ease: ui.EaseInOut},
					{At: 1, Value: 1},
				},
			}},
		},
	}
}

func (e *Engine) animationAttr(classes string) (s.Attr, error) {
	tokens := strings.Fields(classes)
	if len(tokens) == 0 {
		return s.Of(), nil
	}
	var animationClass string
	for _, tok := range tokens {
		parts := splitVariantToken(tok)
		utility := parts[len(parts)-1]
		if len(parts) > 1 {
			if strings.HasPrefix(utility, "animate-") {
				return s.Attr{}, fmt.Errorf("class %q: animation utilities cannot use variants", tok)
			}
			return s.Attr{}, fmt.Errorf("class %q: Animate accepts animate-* classes only", tok)
		}
		if !strings.HasPrefix(tok, "animate-") {
			return s.Attr{}, fmt.Errorf("class %q: Animate accepts animate-* classes only", tok)
		}
		if animationClass != "" {
			return s.Attr{}, fmt.Errorf("Animate accepts only one animate-* class per element; put multiple properties in one Animation")
		}
		animationClass = tok
	}

	name := strings.TrimPrefix(animationClass, "animate-")
	if name == "" {
		return s.Attr{}, fmt.Errorf("invalid animation class %q", animationClass)
	}
	if name == "none" {
		return s.Of(), nil
	}
	anim, ok := e.theme.Animations[name]
	if !ok {
		return s.Attr{}, fmt.Errorf("unknown animation class %q; define %q in Theme.Animations", animationClass, name)
	}
	if err := anim.validate(); err != nil {
		return s.Attr{}, fmt.Errorf("%s: %w", animationClass, err)
	}
	return playAnimation(anim)
}

type compiledTrack struct {
	property Property
	frames   []ui.Keyframe
}

func playAnimation(anim Animation) (s.Attr, error) {
	compiled := make([]compiledTrack, 0, len(anim.Tracks))
	for _, track := range anim.Tracks {
		frames, err := nativeKeyframes(anim.Duration, track.Keyframes)
		if err != nil {
			return s.Attr{}, fmt.Errorf("%s: %w", track.Property, err)
		}
		compiled = append(compiled, compiledTrack{property: track.Property, frames: frames})
	}

	var pose ui.AnimatedPose
	hasPose := false
	var opacity *ui.Animated
	for _, track := range compiled {
		opts := ui.KeyframeOptions{
			Repeat:      anim.Repeat,
			Alternate:   anim.Alternate,
			Delay:       anim.Delay,
			RepeatDelay: anim.RepeatDelay,
			NonMotion:   track.property == PropertyOpacity,
		}
		value := ui.Keyframes(track.frames, opts)
		switch track.property {
		case PropertyX:
			pose.X, hasPose = value, true
		case PropertyY:
			pose.Y, hasPose = value, true
		case PropertyScale:
			pose.Scale, hasPose = value, true
		case PropertyRotate:
			pose.Rotate, hasPose = value, true
		case PropertyOpacity:
			opacity = value
		}
	}

	attrs := make([]s.Attr, 0, 2)
	if hasPose {
		attrs = append(attrs, ui.LivePose(pose))
	}
	if opacity != nil {
		attrs = append(attrs, ui.LiveOpacity(opacity))
	}
	return s.Of(attrs...), nil
}

func nativeKeyframes(duration time.Duration, frames []Keyframe) ([]ui.Keyframe, error) {
	out := make([]ui.Keyframe, 0, len(frames)+1)
	var prev time.Duration
	for i, kf := range frames {
		at := time.Duration(float64(duration) * float64(kf.At))
		if kf.At == 1 {
			at = duration
		}
		if i > 0 && at <= prev {
			return nil, fmt.Errorf("keyframe %d lands at %v, not after %v in a %v duration", i, at, prev, duration)
		}
		out = append(out, ui.Keyframe{At: at, Value: kf.Value, Ease: kf.Ease})
		prev = at
	}
	if prev < duration {
		last := frames[len(frames)-1].Value
		out = append(out, ui.Keyframe{At: duration, Value: last})
	}
	return out, nil
}
