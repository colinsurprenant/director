# 3. Context and scope

What Director talks to (harnesses, the repository, the tracker) and what is deliberately outside it.

Only the rule for harnesses is written so far.

## What may become a harness adapter

Director integrates with the **harness**, the program that runs the agent session (Claude Code, Codex, OpenCode, GitHub Copilot CLI, Google Antigravity CLI), and not with the model behind it. A provider gateway or an endpoint setting (OpenRouter, a z.ai endpoint, Bedrock-style routing) is therefore not an adapter target: a session pointed at one is already covered by the adapter of the harness it runs in. A new harness has to pass two tests. Its session lifecycle must be hookable, meaning that something can put context into a session at its start and that the agent can run the `director` command from its shell. And people who run several coding-agent workstreams must really be using it. How the adapters are built is in [section 5](05-building-block-view.md#harness-adapters).

Sources: `01M0G4PCN395WP7F0EANJ0W7T6`
