// SPDX-License-Identifier: Apache-2.0

package gcp

// PostConvertHook leaves out adaptive protection thresholds that are not set.
func (g *SecurityPoliciesGenerator) PostConvertHook() error {
	const thresholds = "adaptive_protection_config.layer_7_ddos_defense_config.threshold_configs."
	g.OmitZero("google_compute_security_policy",
		thresholds+"auto_deploy_expiration_sec",
		thresholds+"detection_relative_to_baseline_qps",
	)
	return nil
}
