---
name: validate-release
description: Validates Anchor from end to end before a release and gives a GO or NO-GO report. Use when the user asks to validate the product or to check that a release can go out.
argument-hint: "[what to look at more closely]"
context: fork
agent: release-tester
---

Validate the current commit of Anchor for a release. Follow all your steps and finish with the report.

Extra attention requested by the user (empty means none): $ARGUMENTS
