### Use with PagerDuty

Example:

```
# Set PAGERDUTY_TOKEN in the environment first.
./terraformer import pagerduty -r team,schedule,user
```
The token (`-t` or `PAGERDUTY_TOKEN`) is used only for discovery and refresh; it is not written to the generated `provider.tf`. Set `PAGERDUTY_TOKEN` in the environment when running Terraform against the generated code.

Instructions to obtain a Auth Token: https://developer.pagerduty.com/docs/rest-api-v2/authentication/

PagerDuty [removed rulesets and event rules from its web app](https://docs.pagerduty.com/ai-automation/aiops/rulesets)
on January 31, 2025. Their API still works, so Terraformer still imports them.
Move to Event Orchestration, which Terraformer does not import.

List of supported PagerDuty resources:

* `business_service`
  * `pagerduty_business_service`
* `escalation_policy`
  * `pagerduty_escalation_policy`
* `ruleset`
  * `pagerduty_ruleset`
  * `pagerduty_ruleset_rule`
* `schedule`
  * `pagerduty_schedule`
* `service`
  * `pagerduty_service`
  * `pagerduty_service_event_rule`
* `team`
  * `pagerduty_team`
  * `pagerduty_team_membership`
* `user`
  * `pagerduty_user`
