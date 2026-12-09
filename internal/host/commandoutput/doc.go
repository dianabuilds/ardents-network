// Package commandoutput writes bounded command reports and receipts to caller-owned
// sinks. It preserves the selected receipt/report error classification and joins
// native output, including the same-executable helper needed for blocking inherited
// streams. It never changes borrowed descriptor flags or closes the caller's sink.
// Writer keeps file redirection; Final supplies the existing short cancellation
// grace period. Callers choose the report, its public meaning and when to emit it.
// Unix supports native report/receipt sinks; CLI output also supports Windows.
package commandoutput
