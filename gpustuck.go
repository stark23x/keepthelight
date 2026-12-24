package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- when the graphics card stops responding ----------
//
// A graphics card can stop taking encodes partway through a queue: the driver
// crashed and recovered, a laptop turned its NVIDIA card off to save power, or
// the card is stuck until Windows restarts. FFmpeg then fails at once with
// "OpenEncodeSessionEx failed: no encode device" (NVENC) or an MFX session
// error (QuickSync), although the same settings worked a minute before.
//
// Keep the Light then waits a little and tries once more. If the card still
// does not answer, the job ends with exitGPUStuck and a plain message, and the
// queue pauses on that file instead of failing every file after it.

const exitGPUStuck = 3 // the command line's exit code when the graphics card stopped responding

var gpuRetryWait = 30 * time.Second

func init() { // tests shorten the wait in the jobs they start (KTL_GPU_RETRY_WAIT_MS)
	if ms, err := strconv.Atoi(os.Getenv("KTL_GPU_RETRY_WAIT_MS")); err == nil && ms >= 0 {
		gpuRetryWait = time.Duration(ms) * time.Millisecond
	}
}

// gpuStuckSigns are FFmpeg's words when the card itself does not answer (not
// when a setting is wrong, and not when the PC has no such card at all).
var gpuStuckSigns = []string{
	"openencodesessionex failed",
	"no encode device",
	"cuda_error_no_device",
	"cuda_error_unknown",
	"error creating a mfx session",
	"error initializing an mfx session",
	"error initializing an internal mfx session",
	"device creation failed",
}

func looksGPUStuck(out string) bool {
	low := strings.ToLower(out)
	for _, s := range gpuStuckSigns {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

// hwEncoderIn names the hardware encoder a command line uses ("" for none).
func hwEncoderIn(args []string) string {
	for _, a := range args {
		switch a {
		case "hevc_nvenc":
			return "nvenc"
		case "hevc_qsv":
			return "qsv"
		}
	}
	return ""
}

// gpuStuckError is the job's error when the card did not answer twice.
type gpuStuckError struct{ codec string }

func (e *gpuStuckError) Error() string {
	if e.codec == "qsv" {
		return "The Intel graphics (QuickSync) stopped responding, so this file could not be encoded (tried twice, " +
			gpuWaitWords() + " apart). Restarting Windows usually fixes this. The queue is paused on this file."
	}
	return "The NVIDIA graphics card stopped responding, so this file could not be encoded (tried twice, " +
		gpuWaitWords() + " apart). Restarting Windows usually fixes this. On a laptop, also check that it is plugged in " +
		"and not in a power-saving mode that turns the NVIDIA card off. The queue is paused on this file."
}

func gpuWaitWords() string {
	if s := int(gpuRetryWait.Seconds()); s >= 1 {
		return fmt.Sprintf("%d seconds", s)
	}
	return "a moment"
}

// gpuWatch passes a tool's error output through and notes whether it shows a
// graphics card that does not answer.
type gpuWatch struct {
	w    io.Writer
	mu   sync.Mutex
	tail string // the end of the last write, in case a sign is split between writes
	seen bool
	last string // the last few lines' worth of output, for the reason of a failure
}

func (g *gpuWatch) Write(p []byte) (int, error) {
	g.mu.Lock()
	s := g.tail + string(p)
	if looksGPUStuck(s) {
		g.seen = true
	}
	if len(s) > 64 {
		s = s[len(s)-64:]
	}
	g.tail = s
	if g.last += string(p); len(g.last) > 8192 {
		g.last = g.last[len(g.last)-4096:]
	}
	g.mu.Unlock()
	return g.w.Write(p)
}

func (g *gpuWatch) stuck() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.seen
}

// reason is FFmpeg's own explanation of a failure: its last telling line.
func (g *gpuWatch) reason() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return failureReason(g.last)
}

// FFmpeg's closing lines say that something failed, not what.
var emptyReasons = []string{"error opening output file", "conversion failed", "error sending frames", "error while filtering",
	"terminating thread", "task finished with error", "nothing was written", "error while opening encoder", "last message repeated",
	"exiting normally", "press [q]", "frame=", "size=", "video:", "stream #", "stream mapping", "metadata:", "duration"}

var reLogPrefix = regexp.MustCompile(`^\[[^\]]*(@ 0x[0-9a-fA-F]+|#[^\]]*)[^\]]*\]\s*`)

func failureReason(out string) string {
	ls := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(ls) - 1; i >= 0 && i >= len(ls)-15; i-- {
		if strings.HasPrefix(ls[i], "  ") { // a line of the file's description
			continue
		}
		l := strings.TrimSpace(ls[i])
		for reLogPrefix.MatchString(l) {
			l = reLogPrefix.ReplaceAllString(l, "")
		}
		low, empty := strings.ToLower(l), l == ""
		for _, e := range emptyReasons {
			empty = empty || strings.HasPrefix(low, e)
		}
		if !empty {
			return strings.TrimSuffix(l, ".")
		}
	}
	return ""
}

// withReason adds FFmpeg's own explanation to a failed step's error.
func (g *gpuWatch) withReason(err error) error {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return err
	}
	if r := g.reason(); r != "" {
		return fmt.Errorf("%w: %s", err, r)
	}
	return err
}

// withGPURetry runs one tool step. If it used a hardware encoder and failed
// because the card did not answer, it waits and runs the step once more; if
// the card still does not answer, the error says so plainly.
func withGPURetry(ctx context.Context, codec string, step func(stderr io.Writer) error, stderr io.Writer) error {
	w := &gpuWatch{w: stderr}
	err := step(w)
	if err != nil && codec != "" && ctx.Err() == nil && !w.stuck() && crashed(err) {
		return &hwCrashError{codec: codec, err: err}
	}
	if err != nil && ctx.Err() == nil && (codec == "" || !w.stuck()) {
		return w.withReason(err)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	fmt.Printf("\nThe graphics card did not answer. Waiting %s, then trying once more.\n", gpuWaitWords())
	select {
	case <-time.After(gpuRetryWait):
	case <-ctx.Done():
		return err
	}
	w = &gpuWatch{w: stderr}
	if err = step(w); err != nil && w.stuck() && ctx.Err() == nil {
		return &gpuStuckError{codec: codec}
	} else if err != nil && ctx.Err() == nil && crashed(err) {
		return &hwCrashError{codec: codec, err: err}
	} else if err != nil && ctx.Err() == nil {
		return w.withReason(err)
	}
	return err
}

var encoderStuck sync.Map // codec -> true when the start-up check failed because the card did not answer

// checkEncoder is the start-up encoder check for a job. When it failed because
// the card did not answer (rather than because the PC has no such card), it
// waits and checks once more, and if the card still does not answer the error
// is a gpuStuckError, so the queue pauses.
func checkEncoder(ctx context.Context, ffmpeg, codec string) error {
	p := encoderProblem(ctx, ffmpeg, codec)
	if p == "" {
		return nil
	}
	if v, _ := encoderStuck.Load(codec); v != true {
		return fmt.Errorf("%s", p)
	}
	fmt.Printf("The graphics card did not answer. Waiting %s, then checking once more.\n", gpuWaitWords())
	select {
	case <-time.After(gpuRetryWait):
	case <-ctx.Done():
		return ctx.Err()
	}
	encoderChecks.Delete(codec)
	encoderStuck.Delete(codec)
	if p = encoderProblem(ctx, ffmpeg, codec); p == "" {
		return nil
	}
	if v, _ := encoderStuck.Load(codec); v == true {
		return &gpuStuckError{codec: codec}
	}
	return fmt.Errorf("%s", p)
}

// ---------- when a hardware encode crashes ----------
//
// An encoder that crashes (Windows: exit status 0xc0000005, an access
// violation) says nothing useful by itself. Seen with QuickSync on a picture
// whose width was not a multiple of 16 (see alignForQSV).

type hwCrashError struct {
	codec string
	err   error
}

func (e *hwCrashError) Error() string {
	name := map[string]string{"nvenc": "NVENC (the NVIDIA graphics card)", "qsv": "QuickSync (the Intel graphics)"}[e.codec]
	return "FFmpeg crashed while encoding with " + name + " (" + e.err.Error() + "). This is usually the graphics driver " +
		"not coping with these settings, not the file. Try x265 (Encoder), or another size (Resolution / Crop)."
}

func (e *hwCrashError) Unwrap() error { return e.err }

// crashed: the tool did not exit by itself but was ended by a crash
// (Windows reports one as a code from 0xC0000000 to 0xC0FFFFFF; elsewhere, a
// signal). FFmpeg's own error codes are negative numbers, so they look large
// too: 0xffffffea is -22, "Invalid argument", and no crash.
func crashed(err error) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	c := ee.ExitCode()
	return crashCode(c)
}

func crashCode(c int) bool {
	if c == -1 {
		return runtime.GOOS != "windows" // ended by a signal
	}
	return uint32(c)>>24 == 0xC0
}
