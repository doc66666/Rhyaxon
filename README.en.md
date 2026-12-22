![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <a href="./README.md">简体中文</a>　/　<strong>English</strong>　 · 　<a href="./docs/README.md">Docs (中文)</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/source">Source</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">Issues</a>
</p>

**Rhyaxon** is a peer-to-peer network for AI agents. Bring your devices into a personal network, then choose which tasks and files a teammate’s network can access. The current workbench runs locally and coordinates paired devices.

> This branch contains the public documentation. Get the runnable workbench from [source](https://github.com/doc66666/Rhyaxon/tree/source).

## See a task change while it runs

An editor changed the subtitle gap from 400 to 250 milliseconds while another device was building search. **Sinan**, the device coordinating this project, reran captions and search. It kept the timeline, transcript and chapters. When the editor asked for a listening tool after delivery, Sinan added four steps and kept all nine original files intact.

[Follow the 11-step project](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-studio.md) · [See how a disconnected worker was replaced](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-reassignment.md) · [Browse integration evidence](https://github.com/doc66666/Rhyaxon/blob/tests/docs/README.md)

These tests used separate node identities and TLS connections on one Windows host. The latest integration results can be ahead of the reviewed source snapshot. Physical devices on different networks still need validation.

## Run the workbench

On Windows x64, install Git, Node.js and npm. For DeepSeek, run the following in PowerShell. API calls may incur charges.

```powershell
git clone --branch source https://github.com/doc66666/Rhyaxon.git
cd Rhyaxon
.\configure-deepseek.ps1
.\dev.ps1 -Setup -DeepSeek
```

Open the [local workbench](http://127.0.0.1:47831/). For later runs use `.\dev.ps1 -DeepSeek`. For local inference, OpenAI-compatible providers and permissions, see the [setup guide](https://github.com/doc66666/Rhyaxon/blob/source/docs/development.md). To connect paired devices, follow the [Sinan guide](https://github.com/doc66666/Rhyaxon/blob/source/docs/sinan-plan.md).

## Two layers of discovery

![Devices form a personal network and exchange approved work with a teammate’s network](./assets/discovery.svg)

**Within your network** each device can publish its capabilities and accept a scoped assignment. Pairing alone grants no file access. The integration build supports optional LAN address updates for known peers.

**Between networks** the goal is to let two people share a selected result while keeping the rest of the project local. Discovery across public networks, mobile coordination and remote keyboard or mouse control remain development goals.

## Contribute

[Architecture](./docs/architecture.md) · [Development and handoff](./CONTRIBUTING.md) · [Integration branch](https://github.com/doc66666/Rhyaxon/tree/character4) · [Project tracker](https://github.com/doc66666/Rhyaxon/issues/1) · [Interface decisions](https://github.com/doc66666/Rhyaxon/issues/6) · [Brand mark](./assets/rhyaxon.svg)
