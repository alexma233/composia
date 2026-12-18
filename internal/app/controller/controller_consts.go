package controller

import (
	"time"
)

const (
	heartbeatOfflineAfter = 45 * time.Second
	offlineSweepInterval  = 15 * time.Second
	taskExecutionLease    = 60 * time.Second

	backupProviderRustic = "rustic"

	composeRecreateAuto  = "auto"
	composeRecreateNo    = "no_recreate"
	composeRecreateForce = "force_recreate"

	dnsRecordTypeA     = "A"
	dnsRecordTypeAAAA  = "AAAA"
	dnsRecordTypeCNAME = "CNAME"

	imageUpdateDiscoveryAuto    = "auto"
	imageUpdateDiscoveryGitHub  = "github"
	imageUpdateDiscoveryGitLab  = "gitlab"
	imageUpdateDiscoveryForgejo = "forgejo"
	imageUpdateDiscoveryMerge   = "merge"
	imageUpdatePolicyDigest     = "digest"
)
