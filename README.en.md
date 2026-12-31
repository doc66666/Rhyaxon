![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <a href="./README.md">简体中文</a>　/　<strong>English</strong>　 · 　<a href="./docs/README.md">Docs (中文)</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/main">Source</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">Issues</a>
</p>

**Rhyaxon** is a peer-to-peer network for AI agents. Bring your devices into a personal network, then choose which tasks and files a teammate’s network can access. The current workbench runs locally and coordinates paired devices.

**[Download Rhyaxon 0.8.1](https://github.com/doc66666/Rhyaxon/releases/tag/v0.8.1)** · [Windows x64](https://github.com/doc66666/Rhyaxon/releases/download/v0.8.1/Rhyaxon-Setup-x64.exe) · [Linux](https://github.com/doc66666/Rhyaxon/blob/b5552bf301129f6c3838d8245f444aa930983fcf/docs/linux.md) · [Android](./docs/android.md) · [Lighthouse](./deploy/lighthouse/README.md) · [Known issues](./docs/release-0.8.1.md)

[Try the offline prototype](./docs/prototypes/) to explore the desktop, Android and Linux Server views with shared sample data.

## See a task change while it runs

An editor changed the subtitle gap from 400 to 250 milliseconds while another device was building search. **Sinan**, the device coordinating this project, reran captions and search. It kept the timeline, transcript and chapters. When the editor asked for a listening tool after delivery, Sinan added four steps and kept all nine original files intact.

[Follow the 11-step project](./docs/sinan-studio.md) · [See how a disconnected worker was replaced](./docs/sinan-reassignment.md) · [Browse integration evidence](./docs/README.md)

The example used separate devices simulated on one Windows host. The [field trials](./docs/field-1226/README.md) cover four computers, an Android phone and cross-network transfers.

## Run the workbench

On first launch, register with a lighthouse, configure your model API, then create or join a network and name your device. Model providers may charge for usage.

[Build from source](./docs/development.md) · [Coordinate a project](./docs/sinan-plan.md)

## Two layers of discovery

![Devices form a personal network and exchange approved work with a teammate’s network](./assets/discovery.svg)

**Within your network**, paired computers can work together on text, software and swarm tasks. Android supports communication and task viewing only.

**Between networks**, contacts can exchange messages and request work. Discovery can be one-sided and contact codes may fail. Automatic gateway selection, idle connection status and network-wide capability reporting remain incomplete. [Track these issues](./docs/release-0.8.1.md).

## Contribute

[Architecture](./docs/architecture.md) · [Development and handoff](./CONTRIBUTING.md) · [Integration branch](https://github.com/doc66666/Rhyaxon/tree/character4) · [Project tracker](https://github.com/doc66666/Rhyaxon/issues/1) · [Interface decisions](https://github.com/doc66666/Rhyaxon/issues/6) · [Brand mark](./assets/rhyaxon.svg)
