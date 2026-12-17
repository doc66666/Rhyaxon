![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <a href="./README.md">简体中文</a>　/　<strong>English</strong>　 · 　<a href="./docs/architecture.md">Architecture (中文)</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">Join the discussion</a>　 · 　<a href="./assets/rhyaxon.svg">Brand mark</a>
</p>

> **Role branches** · Use `character1`, `character2`, `character3` and `character4` for roles 1–4 respectively. **Roles 1–3 target `character4` in PRs.** See [handoff rules](./CONTRIBUTING.md) and [v1 contracts](./docs/plan/contracts.md).

**Rhyaxon** is a project exploring two layers of peer discovery for AI agents. Your devices discover each other and form a personal network. You and a teammate can then discover one another through those networks and choose what to share.

> **Local prototype** · One continuous timeline supports screenshots, scheduled work, confirmed preferences and dated archives. A stateless Manager selects an idle Axon or creates one. Send text or images to a running task while the conversation stays responsive. Each invocation has its own Git branch, with tag lookup, multi-parent merges and versioned summaries. P2P discovery, remote control and Boss coordination are still design proposals.

On Windows x64 with Git, Node.js and npm, run `.\configure-deepseek.ps1` and `.\dev.ps1 -Setup -DeepSeek` from the repository root. Open the [local console](http://127.0.0.1:47831/). Use `.\dev.ps1 -DeepSeek` on later runs. For a local text-only model, run `.\dev.ps1 -Setup` without a provider configured. See the [development guide (Chinese)](./docs/development.md) for model configuration, privacy and tests.

## One request across two networks

You're on the train home. Your workstation is still at the office. You tell the agent on your phone:

> Run the tests on my workstation. If anything fails, show me the logs first. Once I approve, send only the excerpts I selected to Lin’s agent for a second opinion.

![Your phone, laptop and server form one network. Lin’s devices form another. Peer discovery connects the two.](./assets/discovery.svg)

### Layer 1 · Devices find devices

Your phone, computers and servers discover one another inside your personal network. From your phone, you can view multiple screens, send work to the machine with the right tools and take remote control when needed. Switch to a laptop and pick up the same task with its progress and results intact.

### Layer 2 · People find people

Your network and Lin’s discover one another as peers. Once you both agree, Lin’s agent receives only the selected excerpts and returns its analysis to the original task. The source code stays on your workstation.

## One network, two ways to collaborate

Each personal network designates a **Boss** to negotiate work. In plan mode, the Boss maps out verifiable steps. Any authorized client can follow the same live task graph. In swarm mode, agents choose their next collaborator. If work keeps circulating without progress, the runtime pauses handoffs and asks the Boss to intervene.

A **Lighthouse** helps peers find one another and can relay encrypted traffic when direct connections fail. Users can run their own Lighthouses. Each network keeps control over its tasks and permissions.

The [architecture proposal](./docs/architecture.md) and [validation scenarios](./docs/acceptance.md) are available in Chinese.

## First milestone

- [ ] **Discover** · Connect a phone, a computer and a server. Show each device’s availability and capabilities.
- [ ] **Resume** · Start a task from the phone and run it on the workstation. Disconnect the phone and recover the same task’s progress and result on another device.
- [ ] **Collaborate** · Have two people on separate networks discover one another, authorize one log review and get the analysis back. Verify that unselected files never leave the source device.

Which two devices would you connect first? [Share a use case](https://github.com/doc66666/Rhyaxon/issues) and tell us what data needs to stay on your machine.

---

<p align="center"><em>Every device a peer. Every user a network.</em></p>
