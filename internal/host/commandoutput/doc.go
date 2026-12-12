// Package commandoutput writes bounded command reports and receipts to caller-owned
// sinks. It preserves the selected receipt/report error classification and joins
// native output, including the same-executable helper needed for blocking inherited
// streams. It never changes borrowed descriptor flags or closes the caller's sink.
// Writer keeps file redirection; Final supplies the existing short cancellation
// grace period. Callers choose the report, its public meaning and when to emit it.
// Unix supports native report/receipt sinks; CLI output also supports Windows.
//
// write_budget_test.go checks Writer and Final across the native dispatch paths.
// payload_test.go checks bounded reads and measures payload allocations.
// exchange_test.go checks process launch, status exchange and joined retirement.
// writer_native_test.go covers native progress, lease loss and file redirection.
package commandoutput
