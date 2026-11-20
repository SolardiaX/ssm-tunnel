// Package probe implements three-layer liveness probing (design doc 4.13).
//
// Never probe the core's own listening port (always true); probe the plugin's random port or end to
// end. End-to-end slowness or failure acts only after 3 consecutive misses, and a success resets the
// count immediately; a refused connection on the plugin port is conclusive. Probes are injectable
// function fields and return a human-readable reason even on success.
package probe
