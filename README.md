# Burrow

[![CI](https://github.com/sirin-interact/Burrow/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sirin-interact/Burrow/actions/workflows/ci.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/sirin-interact/Burrow?logo=go&logoColor=white&color=007d9c)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-376591)](LICENSE)

Burrow is a Minecraft: Java Edition proxy written in Go that is going to run existing Velocity plugins. It is to Velocity what [Gopher](https://github.com/sirin-interact/Gopher) is to Paper.

**It cannot accept players yet.** This repository holds the architecture, a survey of 1,147 plugins, and the frame that the code goes into. The [order of work](#order-of-work) says what comes when.

## What it is for

A proxy stands between the players and the servers of a network, and almost all it does is pass packets on. Burrow does that in Go, and starts a JVM only for the plugins. These are the aims; none of them is reached yet:

- **The folder of a Velocity proxy keeps working**: `velocity.toml`, `forwarding.secret`, `plugins`. Only the start line changes. Burrow does not rewrite these files, so an owner can go back to Velocity at any time.
- **Plugins run unmodified**, 99 % of the published ones that start on Velocity 4.4.2 itself.
- **Packets stay in Go unless a plugin reads packets.** With TAB a few kinds go through the JVM, with PacketEvents every packet between client and proxy does. What a backend has compressed and nobody has changed is not compressed again.

## Plugins

We looked into every Velocity plugin that we could get from Modrinth and Hangar to see what they need. The public API alone is enough for 88 % of those that fit Velocity 4.4.2. Another 3 % look for internals of the proxy and go on without them. The others depend on internals: ViaVersion on the network pipeline, TAB on packet objects, Floodgate on the login.

| Burrow offers, one after the other | Plugins that find all they need |
|---|---:|
| the public API | 88.0 % |
| some internal class and field names of Velocity's proxy, for CommandAPI and v4Guard | 91.9 % |
| packets as objects, for TAB and Velocitab | 93.6 % |
| packets as bytes in a netty pipeline, for ViaVersion and PacketEvents | 96.7 % |
| login and raw bytes, for Floodgate and Sonar | 98.5 % |
| plugin managers, and the interface of LimboAPI | 98.98 % |
| three more plugins that need parts of their own | 99.3 % |

These numbers come from reading the jars, not from running them, so they are the most that can be reached. [Compatibility](docs/compatibility.md) explains them, and [plugins.csv](compat/plugins.csv) has every plugin with what it needs.

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/overview-dark.svg">
  <img src=".github/assets/overview-light.svg" alt="The Go process sits between the players and the backend servers and holds sockets, encryption, frames, login and switching. A JVM with the plugins is connected through shared memory. It sees events, and packets only if a plugin asks for them.">
</picture>

This is the plan. Nothing of it runs yet.

**Go owns the connections.** Sockets, encryption, frames, login, switching between servers, limits and the console are in one Go program without cgo. Of the 145 kinds of packets that a 26.4.1 server sends during play, a proxy has to read 18. The rest goes from one socket to the other in long runs, and of a compressed packet only the first bytes are unpacked, to see its id.

**The JVM owns what plugins touch**: events, commands, permissions, scheduler, text. It keeps a copy of players and servers, so a getter of the API is a field access and not a trip to another process.

**Each packet takes the shortest road that the plugins allow.** Burrow looks at the netty handlers that plugins have added, for every player, side and direction separately:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/roads-dark.svg">
  <img src=".github/assets/roads-light.svg" alt="Four roads. Direct: packets stay in Go. Picks: a few kinds of packets go through the JVM. All: every packet does. Raw: the bytes of the socket do.">
</picture>

With LuckPerms and SkinsRestorer every packet stays on the first road. TAB needs the second one. ViaVersion needs the third, but only for players whose version differs from the one of their server.

**Everything about one player has one order.** Events, answers, changes of state and packets of a connection travel through the same pair of ring buffers in shared memory. A plugin that adds a packet handler in `PostLoginEvent` gets every packet that follows. An event handler that takes its time holds up only the player it is about. A packet handler that blocks holds up all players on the same event loop whose packets go through the JVM.

**An event is answered when the plugin is done**, not when its method returns. No thread waits for an `EventTask` that asks a database, and the player can walk while his chat message is being checked.

[The architecture document](docs/architecture.md) has the rest: the ten rules that keep this from deadlocking, login and switching step by step, the plugin host, packages, tests, and what still has to be measured.

## Order of work

| | | Done when |
|---|---|---|
| **M0** | Ground: interfaces, probe, first measurements | the cost of an event and of a packet through the JVM is known |
| **M1** | A proxy without plugins, Minecraft 1.21.11 to 26.4.1 | bots join and switch servers a thousand times |
| **M2** | First plugins, alpha | LuckPerms and SkinsRestorer do the same as on Velocity |
| **M3** | The whole API, beta | at least 1,000 plugins were compared with Velocity |
| **M4** | Packets as objects | TAB and Velocitab |
| **M5** | All packets through netty | ViaVersion and PacketEvents |
| **M6** | Login and raw bytes, all versions from 1.7.2 on, 1.0 | Geyser with Floodgate, Sonar; 95 % |
| **M7** | LimboAPI and the rest | 99 % |

Progress is on the [milestones](https://github.com/sirin-interact/Burrow/milestones).

## Development

Building needs Go 1.26, and JDK 25 as soon as there is a Java side.

```sh
git clone https://github.com/sirin-interact/Burrow.git
cd Burrow
go test ./...
go run ./cmd/burrow --version
```

Read [CONTRIBUTING](CONTRIBUTING.md) before you write code. Its first rule is the most important one: the proxy of Velocity is under the GPL, Burrow is under MIT, so nobody who works on Burrow reads, copies or translates its implementation.

## License

[MIT](LICENSE). Burrow is not affiliated with Mojang, Microsoft or PaperMC, and contains no code from Minecraft or from Velocity's proxy. The API of Velocity, which plugins are built against, is under MIT as well.
