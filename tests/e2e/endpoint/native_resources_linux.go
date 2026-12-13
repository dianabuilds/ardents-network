//go:build linux && (endpoint_platform_native || endpoint_launch_native || endpoint_pair_native)

package endpoint

import (
	"os"
	"strings"
	"testing"
)

// Shared enrolled protected-Endpoint resource fixtures for the real-host
// platform-led native qualifications (F-25 pre-start check and full launch).
// Independently spelled fixed contract bytes, validated by the production
// PrepareEndpointTemplate / fixed-resource owners, never produced from a
// renderer's property map. Worker confinement is the runtime's separate
// observation; these socket bytes match the fixed activation contract.

const endpointPlatformNativeTemplate = `[Unit]
Description=Ardents protected text Endpoint
Requires=ardents-text-reader.socket ardents-text-publisher.socket
After=network-online.target ardents-text-reader.socket ardents-text-publisher.socket
Wants=network-online.target

[Service]
Type=exec
User=ardents-endpoint
Group=ardents-endpoint
SupplementaryGroups=
ExecStart=:@ARDENTS_ENDPOINT_PROGRAM@ endpoint start-installed @ARDENTS_INSTALLATION_ROOT@
WorkingDirectory=/
UMask=0077
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths=@ARDENTS_WRITE_PATHS@
ProtectControlGroups=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
LimitCORE=0
Restart=no
RemainAfterExit=no
KillMode=control-group
TimeoutStopSec=30s
StandardOutput=journal
StandardError=journal
`

const endpointPlatformNativeReaderSocket = `[Unit]
Description=Ardents protected text Reader activation
PartOf=ardents-endpoint.service

[Socket]
ListenStream=/run/ardents-text/reader.sock
Accept=yes
SocketUser=ardents-endpoint
SocketGroup=ardents-endpoint
SocketMode=0600
DirectoryMode=0711
MaxConnections=64
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
`

const endpointPlatformNativePublisherSocket = `[Unit]
Description=Ardents protected text Publisher activation
PartOf=ardents-endpoint.service

[Socket]
ListenStream=/run/ardents-text/publisher.sock
Accept=yes
SocketUser=ardents-endpoint
SocketGroup=ardents-endpoint
SocketMode=0600
DirectoryMode=0711
MaxConnections=64
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
`

const endpointPlatformNativeReaderWorker = `[Unit]
Description=Ardents fixed text reader worker

BindsTo=ardents-endpoint.service ardents-reader-lifetime@%i.service
After=ardents-endpoint.service ardents-reader-lifetime@%i.service
CollectMode=inactive-or-failed

[Service]
Type=exec
Slice=system.slice
ExecStart=/ardents-text worker-reader
RootDirectory=/usr/lib/ardents/text-worker-root
WorkingDirectory=/
Environment=GOMAXPROCS=2 GOMEMLIMIT=96MiB
DynamicUser=yes
User=r%i
SupplementaryGroups=
CapabilityBoundingSet=
AmbientCapabilities=
NoNewPrivileges=yes
PrivateNetwork=yes
PrivateIPC=yes
PrivateDevices=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectControlGroups=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictAddressFamilies=AF_UNIX
SystemCallArchitectures=native
MemoryDenyWriteExecute=yes
SystemCallFilter=~io_uring_setup io_uring_enter io_uring_register bpf ptrace process_vm_readv process_vm_writev perf_event_open keyctl add_key request_key userfaultfd open_tree @mount @module @reboot @swap @raw-io
MemoryMax=128M
TasksMax=32
LimitCORE=0
Restart=no
KillMode=control-group
TimeoutStopSec=2s
StandardInput=socket
StandardOutput=socket
StandardError=null
`

const endpointPlatformNativePublisherWorker = `[Unit]
Description=Ardents fixed text publisher worker

BindsTo=ardents-endpoint.service ardents-publisher-lifetime@%i.service
After=ardents-endpoint.service ardents-publisher-lifetime@%i.service
CollectMode=inactive-or-failed

[Service]
Type=exec
Slice=system.slice
ExecStart=/ardents-text worker-publisher
RootDirectory=/usr/lib/ardents/text-worker-root
WorkingDirectory=/
Environment=GOMAXPROCS=2 GOMEMLIMIT=96MiB
DynamicUser=yes
User=p%i
SupplementaryGroups=
CapabilityBoundingSet=
AmbientCapabilities=
NoNewPrivileges=yes
PrivateNetwork=yes
PrivateIPC=yes
PrivateDevices=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectControlGroups=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictAddressFamilies=AF_UNIX
SystemCallArchitectures=native
MemoryDenyWriteExecute=yes
SystemCallFilter=~io_uring_setup io_uring_enter io_uring_register bpf ptrace process_vm_readv process_vm_writev perf_event_open keyctl add_key request_key userfaultfd open_tree @mount @module @reboot @swap @raw-io
MemoryMax=128M
TasksMax=32
LimitCORE=0
Restart=no
KillMode=control-group
TimeoutStopSec=2s
StandardInput=socket
StandardOutput=socket
StandardError=null
`

const endpointPlatformNativePolkit = `polkit.addRule(function(action, subject) {
    if (action.id == "org.freedesktop.systemd1.manage-units" &&
        subject.user == "ardents-endpoint") {
        return polkit.Result.NO;
    }
});
`

const endpointPlatformNativeTmpfiles = `d /run/ardents-text 0711 ardents-endpoint ardents-endpoint -
`

const nativeLifetimeTemplate = `[Unit]
Description=Ardents ROLE worker lifetime
BindsTo=ardents-text-ROLE@%i.service
PartOf=ardents-text-ROLE@%i.service
StopWhenUnneeded=yes
CollectMode=inactive-or-failed

[Service]
Type=exec
Slice=system.slice
User=ardents-worker-lifetime
Group=ardents-worker-lifetime
RuntimeDirectory=ardents-ROLE-lifetime-%i
RuntimeDirectoryMode=0711
ExecStart=/usr/lib/ardents/worker-lifetime ROLE %i
Restart=no
KillMode=control-group
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
PrivateTmp=yes
PrivateDevices=yes
PrivateNetwork=yes
ProtectSystem=strict
ProtectHome=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_UNIX
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
RestrictNamespaces=yes
MemoryMax=64M
TasksMax=24
TimeoutStopSec=2s
`

// NativeResources returns independent fixed Endpoint resource fixtures.
func NativeResources(t *testing.T) map[string][]byte {
	t.Helper()
	resources := map[string][]byte{
		"ardents-endpoint.service":        []byte(endpointPlatformNativeTemplate),
		"ardents-text-reader.socket":      []byte(endpointPlatformNativeReaderSocket),
		"ardents-text-publisher.socket":   []byte(endpointPlatformNativePublisherSocket),
		"ardents-text-reader@.service":    []byte(endpointPlatformNativeReaderWorker),
		"ardents-text-publisher@.service": []byte(endpointPlatformNativePublisherWorker),
		"50-ardents-text.rules":           []byte(endpointPlatformNativePolkit),
		"ardents-text.conf":               []byte(endpointPlatformNativeTmpfiles),
	}
	resources["ardents-worker-lifetime-linux-amd64"] = buildNativeProgram(t, os.Getenv("ARDENTS_PREBUILT_WORKER_LIFETIME"), "cmd/ardents-worker-lifetime")
	resources["ardents-worker-lifetime.conf"] = []byte(`u ardents-worker-lifetime - "Ardents worker lifetime" /nonexistent /usr/sbin/nologin
`)
	for _, role := range []string{"reader", "publisher"} {
		resources["ardents-"+role+"-lifetime@.service"] = []byte(strings.ReplaceAll(nativeLifetimeTemplate, "ROLE", role))
	}
	return resources
}
