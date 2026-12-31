# Security Policy

## Supported Versions

Security fixes are shipped for the active `v3.x` release series (Mac App Store, Microsoft Store, and Spice Lite builds).

| Version | Supported          |
| ------- | ------------------ |
| v3.x (`>= 3.0.0`) | :white_check_mark: |
| < v3.0  | :x:                |

## Reporting a Vulnerability

We take the security of Spice seriously — especially around local loopback/LAN endpoints (`127.0.0.1:49452` extension bridge and opt-in `49453` MCP server), OS credential vault storage, and App Sandbox / MSIX boundaries. If you believe you have discovered a security vulnerability, please **do not** open a public GitHub issue.

Please report it privately using either of the following channels:

* **GitHub Private Vulnerability Reporting (Preferred):** [Submit a private security advisory](https://github.com/dixieflatline76/Spice/security/advisories/new)
* **Email:** [karl.kwong@gmail.com](mailto:karl.kwong@gmail.com)

We will acknowledge your report within 48 hours and coordinate a fix and disclosure timeline with you.
