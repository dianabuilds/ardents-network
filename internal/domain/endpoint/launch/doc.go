// Package launch binds the authorized Endpoint generation to its installed
// files and configuration. It stages initial and replacement generations and
// verifies the admitted invocation at startup.
// The platform service manager owns process start and stop.
//
// StagePlatformInitial and StagePlatformReplacement verify delivery and stage
// the generation. ReadStartupPlans verifies the executable, configured files and
// manager, then releases its observations before the participant uses the plans.
package launch
