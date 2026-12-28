![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <a href="https://github.com/MF33006"><img src="https://avatars.githubusercontent.com/u/199740062?v=4&amp;s=96" width="44" height="44" alt="@MF33006" title="@MF33006"></a>
  <a href="https://github.com/GroocyX"><img src="https://avatars.githubusercontent.com/u/219960574?v=4&amp;s=96" width="44" height="44" alt="@GroocyX" title="@GroocyX"></a>
  <a href="https://github.com/BlueSkyCrane"><img src="https://avatars.githubusercontent.com/u/331922003?v=4&amp;s=96" width="44" height="44" alt="@BlueSkyCrane" title="@BlueSkyCrane"></a>
  <a href="https://github.com/doc66666"><img src="https://avatars.githubusercontent.com/u/183045643?v=4&amp;s=96" width="44" height="44" alt="@doc66666" title="@doc66666"></a>
</p>

<p align="center">
  <a href="./README.md">简体中文</a>　/　<strong>English</strong>　 · 　<a href="./docs/README.md">Docs (中文)</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/main">Source</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">Issues</a>
</p>

**Rhyaxon** is a peer-to-peer network for AI agents. Bring your devices into a personal network, then choose which tasks and files a teammate’s network can access. The current workbench runs locally and coordinates paired devices.

**[Download for Windows x64](https://github.com/doc66666/Rhyaxon/releases/latest/download/Rhyaxon-Setup-x64.exe)** · [Release notes and checksum](https://github.com/doc66666/Rhyaxon/releases/latest) · [Installation guide](./docs/client-access.md)

[Try the offline prototype](./docs/prototypes/) to explore the desktop, Android and Linux Server views with shared sample data.

## See a task change while it runs

An editor changed the subtitle gap from 400 to 250 milliseconds while another device was building search. **Sinan**, the device coordinating this project, reran captions and search. It kept the timeline, transcript and chapters. When the editor asked for a listening tool after delivery, Sinan added four steps and kept all nine original files intact.

[Follow the 11-step project](./docs/sinan-studio.md) · [See how a disconnected worker was replaced](./docs/sinan-reassignment.md) · [Browse integration evidence](./docs/README.md)

The example used separate devices simulated on one Windows host. The [field trials](./docs/field-1226/README.md) cover four computers, an Android phone and cross-network transfers.

## Run the workbench

Install the Windows x64 desktop package under your current account. The local workbench opens in the app or your default browser. Join a network before configuring a model if you wish. Use **Model & API** to enable inference on this device. API providers may charge for usage.

[Build from source](./docs/development.md) · [Coordinate a project](./docs/sinan-plan.md)

## Two layers of discovery

![Devices form a personal network and exchange approved work with a teammate’s network](./assets/discovery.svg)

**Within your network**, paired devices can work together on text, software and swarm tasks. Each device reports its available tools.

**Between networks**, another user accepts a task in chat. The network supports public rendezvous, relayed connections and a mobile management interface.

## Contribute

[Architecture](./docs/architecture.md) · [Development and handoff](./CONTRIBUTING.md) · [Integration branch](https://github.com/doc66666/Rhyaxon/tree/character4) · [Project tracker](https://github.com/doc66666/Rhyaxon/issues/1) · [Interface decisions](https://github.com/doc66666/Rhyaxon/issues/6) · [Brand mark](./assets/rhyaxon.svg)
