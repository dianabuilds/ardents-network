// Package artifacts owns original Unix-family (Linux and macOS) input
// descriptors and bounded durable publication of operator artifacts. The
// input/directory custody and retained-file identity checks compose the shared
// internal/host/durablefile inspection port. Directory custody is also used by native Source and
// platform input composition. Its file checks grant no domain authority. The
// caller chooses the artifact set, purpose and signing policy. ReadBoundedFile
// closes its descriptor before returning detached bytes. ObservedInputs retains
// the original descriptors through synchronous Source startup and repair checks.
package artifacts
