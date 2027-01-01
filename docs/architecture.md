# Architecture

This is the plan that Burrow is built after. Nothing of it runs yet. Where a number was measured, the text says where; everything else is a decision or an estimate, and [What is not known yet](#what-is-not-known-yet) lists the experiments that may still change it. Whoever changes a decision changes this file in the same pull request.

- [Goal](#goal)
- [Two processes](#two-processes)
- [Four roads for a packet](#four-roads-for-a-packet)
- [The Go side](#the-go-side)
- [Between Go and Java](#between-go-and-java)
- [Ten rules](#ten-rules)
- [Login and switching](#login-and-switching)
- [The plugin host](#the-plugin-host)
- [Who owns what](#who-owns-what)
- [When something goes wrong](#when-something-goes-wrong)
- [Files and the start line](#files-and-the-start-line)
- [Minecraft versions](#minecraft-versions)
- [Packages](#packages)
- [What comes from Gopher](#what-comes-from-gopher)
- [Tests](#tests)
- [Order of work](#order-of-work)
- [What is not known yet](#what-is-not-known-yet)
- [What was not chosen](#what-was-not-chosen)

## Goal

A Velocity owner puts Burrow into the folder, changes the start line, and everything goes on: the same `velocity.toml`, the same plugins, the same backends.

**99 % of the published plugins that start on Velocity 4.4.2 work on Burrow**, measured in one automatic run that puts both proxies through the same scenes. The base is not "all plugins that exist", because Velocity itself no longer runs all of them: of 1,147 published plugins, 68 use members that 4.4.2 does not have any more, mostly since Adventure 5, or need a plugin that does.

[Compatibility](compatibility.md) has the survey behind that number. Its result decides most of this document: the public API alone is enough for 88 % of these plugins, and the rest reaches for the inside of the proxy.

Second come speed and memory. A proxy spends its life moving packets that nobody wants to see, so those must cost next to nothing.

## Two processes

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../.github/assets/overview-dark.svg">
  <img src="../.github/assets/overview-light.svg" alt="The Go process sits between the players and the backend servers and holds sockets, encryption, frames, login and switching. A JVM with the plugins is connected through shared memory. It sees events, and packets only if a plugin asks for them.">
</picture>

`burrow` is one Go program without cgo. It owns the sockets, ciphers, compression, protocol states, login, switching, limits, files and the console.

`java`, version 25 or newer, runs beside it when `plugins` holds a jar with a `velocity-plugin.json`. It owns everything a plugin touches: the plugins, events, permissions, scheduler, command tree and text. Without plugins there is no JVM.

They share memory. A plugin that breaks its JVM does not break the proxy, and the garbage collector of the JVM never stands between a player and a server, unless a plugin has put itself there.

## Four roads for a packet

Most of what makes Burrow fast and most of what makes it compatible meet in one question: who needs to see this packet?

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../.github/assets/roads-dark.svg">
  <img src="../.github/assets/roads-light.svg" alt="Four roads. Direct: packets stay in Go. Picks: a few kinds of packets go through the JVM. All: every packet does. Raw: the bytes of the socket do.">
</picture>

A player has two or three *legs*: one to the client, one to the backend, and during a switch one to the next backend. Each leg has two *flows*, in and out. Every flow has its own road, and the road follows from the netty handlers that plugins have put into the pipeline of that leg at this moment:

| Road | When | What crosses to the JVM |
|---|---|---|
| direct | no plugin has a handler there | nothing |
| picks | a known handler at the place of packet objects, such as TAB's | the packet kinds that this handler looks at |
| all | any other handler up to the frame codec, such as those of ViaVersion and PacketEvents | every packet, decrypted and inflated |
| raw | a handler on the socket side of frame, compression or cipher, such as Sonar's | bytes |

A flow can change between direct, picks and all at any time between two packets. Raw is only possible from the first byte on, and can only be left before compression and encryption begin, so no cipher state ever moves between the processes. Who stays longer, for example a player whom Sonar is still checking, stays raw until the end, and the JVM does his compression and encryption.

Which packets a handler looks at stands in `host/handlers.tsv`: class of the handler, fingerprint of its instructions, packet kinds, tested version. An unknown handler gets everything. That is always right, only slower. ViaVersion's handlers have a row that says "ask": when client and backend speak the same version, ViaVersion itself reports that it has nothing to do, and the flow goes back to direct.

So the cost depends on the plugins. With LuckPerms and SkinsRestorer every packet stays in Go. With TAB a few kinds cross. With PacketEvents every packet between client and proxy does, and no claim about speed may hide that.

## The Go side

### Frames

A proxy for Velocity plugins has to read 18 of the 145 kinds of packets that a 26.4.1 server sends during play, and 14 of the 69 that a client sends. Everything else is passed on. So the unit of work is not the packet but the *run*: the longest row of frames in the read buffer that nobody wants to see.

1. The reader of a leg reads up to 64 KiB.
2. It walks the frames. For each one it needs the length and the id. In a compressed frame the id is in the first bytes, so it inflates only those. In a recording of 237 packets that took 49 compressed bytes in the median and 3 µs, against 92 µs for the whole packet (zlib from Python, so only the relation counts).
3. A table for protocol, state and direction says what to do with the id: `forward`, `watch` (forward, and give the session a copy), `take` (the session decides), `own` (ends here).
4. A run of `forward` frames goes to the other leg as one piece of memory, and from there through the cipher into one write.

**A frame that nobody changed is never compressed again.** A compressed frame from a backend may go to the client as it is, whatever the two thresholds are, as long as both legs have compression on: vanilla clients accept compressed packets below their threshold. In the other direction the frame must be uncompressed or at least as large as the threshold of the backend. This follows from the documentation and is one of the first things to try with real clients.

What comes from a client is little and not trusted. It is always inflated and checked.

### Goroutines

Each leg has a goroutine that reads. Writers are a few goroutines shared by all legs, because encryption wants company: Minecraft's AES-CFB8 is a chain in which every byte waits for the one before, and Gopher's assembly interleaves 16 connections to keep the AES unit busy. On an i9-14900K that is 1,080 MB/s per core with 16 connections and 147 MB/s with one. Gopher fills these lanes once per tick. A proxy has no tick, so a leg with something to send queues up, and a writer takes what is there.

Login and switching have a goroutine of their own. The one that reads never waits for a plugin, see rule 6.

### Back pressure

The queue of a leg is the only buffer. When more than 128 KiB wait for a client, the reader of his backend stops until it is down to 32 KiB, and TCP tells the backend. No player can use up the memory of the others.

### The queue and its slots

The outbound queue of a leg holds three things: bytes, *slots* and changes of format.

A slot keeps a place for something that is not there yet. A batch of packets goes to the JVM: slot. Later frames line up behind it, and when the batch returns it fills its place. After `start_configuration` nothing may be sent until the client answers: slot. A large packet is being compressed by somebody else: slot. A plugin that is slow holds up its player and nobody else.

A change of format says that from here on frames are compressed or encrypted. It stands in the queue at its place, so a packet is always framed in the way that held when its turn came.

One mechanism for all of these means one property test: random filters, delays, switches and deaths of the JVM, numbered packets, and at the end every packet must have arrived once, in order, and in the right format.

## Between Go and Java

Both processes map the same memory. It is divided into *lanes*, each a pair of ring buffers.

- Lane 0 carries what belongs to no connection: start, settings, the list of servers, console, log, server list pings.
- A connection uses one other lane from its first to its last record, for everything: events, answers, changes of state, packets. So everything about one player has an order, by construction. With separate rings for events and packets a plugin could see the tab list of the new server while `getCurrentServer()` still says the old one.

There is one lane for connections if no plugin touches packets, otherwise half as many as the machine has threads, two at least and eight at most.

| Record | Direction | Meaning |
|---|---|---|
| `Event` | to Java | an event of the API; answered by `Return` or `Error` with the same number |
| `Call` | both | a question: run a command or complete one; connect a player or ping a server |
| `Note` | both | a change that needs no answer: a player joined, his server changed; disconnect him, this is the new set of channels |
| `Open`, `Close` | both | a leg that plugins see; its end |
| `Packets` | both | a batch, with the phase it belongs to |
| `State` | both | protocol state, threshold, cipher of one flow, at its place between two packets |
| `Road` | to Go | the filter of one flow |
| `Mark` | both | comes back when everything before it is through |
| `Writable` | to Java | for `channel.isWritable()` |

What crosses is declared in `host/idl/burrow.idl`, and the code that packs and unpacks it is generated for both sides, as in Gopher.

**An event is answered when its future completes**, not when the handler returns. Velocity's `EventTask` and `Continuation` may finish minutes later on another thread, and no thread of ours waits for them. Go holds only what the event is about. While a chat message waits for a plugin, the player can walk.

**Events that nobody listens to stay in Go.** The JVM keeps one bit per event in shared memory. The same holds for plugin messages on channels that nobody has registered, and for commands whose first word belongs to no plugin.

**Getters do not cross.** In a proxy nothing stands still while a handler runs, so the JVM has its own copy of players, servers and settings, kept up to date by notes. `player.getUsername()` is a field access.

## Ten rules

They came out of trying to break earlier versions of this design. Each rule gets tests that carry its number, like `TestR4HookBeforeAnswer`.

**1. The reader of a lane runs no plugin code.** One Java thread per lane applies notes and hands events and packets on. It waits for nothing but the ring. VPacketEvents, for example, waits with `join()` inside of a packet handler; on the reader that would stop every player of the lane, and if it waits for an answer from Go, for ever.

**2. Handlers run on a pool without an upper limit**, as the API promises. With a limit, that many handlers waiting for a connection would leave no thread to tell them that it is there. What completes the futures of calls has an executor of its own.

**3. One connection, one order.** All records about a connection use its lane. What a handler does before it ends is in the ring before its answer.

**4. A new handler in the pipeline is known before `addBefore` returns.** A plugin adds its handler in `PostLoginEvent` and expects every packet after it. If the news came later than the answer to the event, Go would already have sent packets past it. netty asks the channel for its event loop while it adds a handler, on the same thread; our channel answers, looks at the pipeline and writes the `Road` record there.

**5. A slot has an owner, and a packet has a phase.** The silence after `start_configuration` belongs to Go, and nothing from the JVM may fill it. A title that a plugin sends at that moment carries the number of the phase it was made in. It is kept until the player is back in the game, or dropped if it makes no sense any more. Without that the client would get it in the wrong state and disconnect.

**6. Reading and waiting are two goroutines.** While `LoginEvent` waits for a database, somebody has to notice that the client has gone, and to deliver an answer of the client that the plugin may be waiting for.

**7. Before play, one frame at a time.** On a leg that plugins see, the next frame of a login is only taken from the buffer when the one before has come back and the session has dealt with it, because it may have switched on compression. Since 26.4 that moment differs between versions, and ViaVersion bridges the difference inside of the pipeline, where Go cannot see it. Handshake and login start go together, as real clients send them.

**8. The JVM may change the format of a leg.** ViaBackwards answers a 26.4 backend by itself and then sets the compression on the connection object. Everything that one turn of the event loop produces is published together, so that the answer never leaves before the change.

**9. A record explains itself.** Where the JVM names a server it sends name, host and port, because a plugin may have registered that server a microsecond ago, or not at all: `createRawRegisteredServer` makes servers that are on no list.

**10. Whoever finishes a frame closes its slot.** The goroutine that reads a lane only hands on what came back. Comparing with the original, framing and compressing is done by a goroutine of that leg. Otherwise one chunk of 49 KB would hold up the events of everybody on the lane. Packets that came back unchanged use their original frame.

Why nothing can wait in a circle:

| Who waits | For what | What that needs |
|---|---|---|
| reader of a leg | room in the queue of the other leg | a writer, which waits only for its socket, 30 s at most |
| a handler | a future | the reader of the lane and the second executor, which run no plugin code |
| an event loop, in the `join()` of a plugin | the pool | a free thread, and there is always one |
| a plugin thread, when the ring is full | the reader in Go | nothing, it never waits |

A plugin that waits for its own event loop is stuck on Velocity too.

## Login and switching

### Login

26.4 has changed the login. Both forms are needed from the beginning:

| Up to 26.3 (protocol 777) | From 26.4 (778) |
|---|---|
| `PreLoginEvent` | `PreLoginEvent` |
| RSA key exchange, encryption begins at once | X25519 key exchange, encryption begins when the client has acknowledged it |
| Mojang's session server | the same |
| `GameProfileRequestEvent`, `PermissionsSetupEvent`, `LoginEvent` | the same |
| compression begins at once | compression begins with `login_acknowledged` |
| `PostLoginEvent`, `PlayerChooseInitialServerEvent` | the same |

Towards the backend Burrow speaks all four kinds of forwarding of Velocity: none, legacy, BungeeGuard, and modern in its versions 1 to 4. Gopher can read them all and is the other side in the tests.

### Switching

For clients from 1.20.2 on:

| | |
|---:|---|
| 1 | `ServerPreConnectEvent`. The player goes on playing |
| 2 | Connect to the new backend and log in there. Until this is done a failure changes nothing for the player |
| 3 | `PlayerEnterConfigurationEvent`, at most 5 s |
| 4 | End an open bundle, send `start_configuration`, open a slot, begin a new phase. Close the old leg |
| 5 | Acknowledge the login at the new backend, but do not read from it yet. TCP keeps its data |
| 6 | `ServerConnectedEvent` |
| 7 | The client acknowledges. Close the slot, read the new leg |
| 8 | `PlayerConfigurationEvent` and `PlayerFinishConfigurationEvent` at the end of the configuration |
| 9 | The client is in the game. Send the packets that were kept, boss bars, header and footer. `ServerPostConnectEvent` |

The order of events follows the documentation of the API. Its exact places, above all in 5, 6 and 9, are to be recorded on a real Velocity with a probe plugin before this is written.

Before 1.20.2 there is no configuration: the `login` packet of the new backend goes through, followed by one `respawn`, or two before 1.16, and Burrow takes back what the old server left: tab list, boss bars, titles.

An epoch number on every leg keeps packets of the old backend out, also those that were still with the JVM.

### Chat

Chat, commands and their acknowledgements wait in one line per player, because plugins answer whenever they like and signed chat must not change its order. An unchanged message passes on with its original bytes. Since 1.19.1 a proxy can neither change nor drop a signed message without the client noticing; Burrow does what Velocity does.

## The plugin host

The host is written in plain Java against the unmodified `velocity-api` 4.4.2. No public member has been removed from that API since 3.0.1, so one version serves all plugins for 3.x and 4.x. The host has to implement at most 234 methods in 55 interfaces, and carries the same libraries in the same versions as Velocity, because plugins use them without bringing their own: Adventure, Guice, Brigadier, Configurate, Gson, SLF4J and Log4j, netty, Caffeine, fastutil and others.

**Class loading** is arranged as with `java -jar velocity.jar`: API, libraries and host lie on the class path, every plugin has a `URLClassLoader` of its own, and plugins see each other's classes.

**Events.** Order by priority, `EventTask`, `Continuation`, handlers for supertypes, Kotlin's adapters. Plugins also fire their own events, which never leave the JVM.

**Commands.** One live Brigadier dispatcher. CommandAPI and others put nodes straight into it, so the host watches its root instead of trusting `CommandManager.register`. The host encodes the nodes that a player may use, and Go splices them into the tree of the backend without decoding that.

**Text and packets for API calls are made in Java.** `player.sendMessage`, titles, tab list, boss bars: plugins register translations in the real Adventure, and packet plugins expect to see these packets in the pipeline. Go writes only its own few messages.

**The netty pipeline.** A leg that plugins see has a real netty channel without a socket, with the handler names of Velocity in their order. Plugins look them up by name.

### Names of the inside

About one plugin in eight needs something of the proxy that is not API. Often it is little: SkinsRestorer, on a quarter of all proxies, only asks whether a class `com.velocitypowered.proxy.Velocity` exists. Sometimes it is much: LimboAPI links to 230 members.

Burrow answers with classes of its own under these names. They are thin. Each declares only what a plugin has been seen to use and hands over to our code.

- Every class, field and method of this kind has a row in `host/names/names.tsv`: what it does here, which plugins need it, and where the name was seen. A test compares the file with the classes in both directions.
- The names come from what plugins refer to, and from lists of names and descriptors. **Nobody who works on this reads the code of Velocity's proxy**, and no class of it is shipped. It is under the GPL, Burrow is under MIT. See [CONTRIBUTING](../CONTRIBUTING.md).
- Half of an inside is worse than none: a plugin that finds the first class believes that the rest is there too. So jars are scanned before the JVM starts. A plugin that needs what Burrow does not have is refused with one line in the log that says what is missing. The owner can overrule that.

[Compatibility](compatibility.md) lists the steps in which this grows.

### LimboAPI

LimboAuth, LimboFilter and their relatives build on LimboAPI, which rebuilds half of the proxy for itself. Burrow holds such players in Go and brings a plugin with the id `limboapi` of its own, which implements LimboAPI's public interface. That interface is MIT. The plugin itself is AGPL, so nothing of it may be shipped; what dependent plugins use from its jar is taken from the copy in the owner's `plugins` folder.

## Who owns what

| State | Owner | The other side |
|---|---|---|
| connections, protocol states, phase, compression, encryption | Go | the JVM gets notes, and objects that show them |
| players, their server, ping, client settings | Go | copy in the JVM |
| list of servers | the JVM while it runs, because `registerServer` has to return at once | Go gets every change |
| registered channels, first words of commands | the JVM | Go has the set; while a newer one is on its way, Go asks |
| permissions, command tree, scheduler, translations | the JVM | - |
| tab list | the JVM, if a plugin uses it | otherwise nobody: the packets just pass |
| chat order, resource packs, boss bars during a switch | Go | the JVM gets events |
| `velocity.toml`, `forwarding.secret`, log, console | Go | copy of the settings |

## When something goes wrong

| | |
|---|---|
| A handler hangs | After 10 s the log names plugin, event and player. It is not ended: only what belongs to this event waits. |
| A packet handler hangs | The players whose packets it gets stand still, all of those on its event loop. After 30 s they are disconnected. |
| The JVM does not answer at all | After 60 s it is ended, as if it had crashed. The limit is a setting; a heap dump may take longer. |
| The JVM is gone | Everybody is disconnected with a message, new players wait up to 20 s, the JVM starts again. The third time within ten minutes Burrow ends. |
| A plugin needs what Burrow does not have | It is not started, and the log says why. |
| A client or backend sends nonsense | That connection is closed. |

Keeping players on their server while the JVM restarts would be possible. It is not the default, because plugins for logins, bans and lobbies build their state when somebody joins, and a player whom they do not know might pass them. It can become a setting once it has been tried with such plugins.

## Files and the start line

Burrow reads the files of a Velocity folder and keeps its own things in `.burrow`:

| | |
|---|---|
| `velocity.toml` | Read in every `config-version` from 1.0 to 2.9, never rewritten, so that the way back stays open. If there is none, Burrow writes one |
| `forwarding.secret`, `VELOCITY_FORWARDING_SECRET` | as in Velocity |
| `plugins/`, `lang/`, `server-icon.png`, `logs/` | as in Velocity, with the same form of log lines, because panels read them |
| `burrow.toml` | What only Burrow has. Read if it is there; `burrow --write-config` writes one |

In the start line `burrow` takes the place of `java`. `burrow -Xmx512M -jar velocity.jar` works: options of the JVM go to the one with the plugins, and `-jar velocity.jar` is ignored.

## Minecraft versions

Velocity 4.4.2 accepts 54 protocol versions, from 1.7.2 to 26.4.1. ViaVersion does not save us any of them: it asks the API which versions the proxy speaks, and the API says all 54. So 1.0 needs them all, in steps.

Ids of packets change with almost every version, so nobody writes them by hand. `packets.tsv` has one line for each kind of packet that Burrow knows, with the versions in which its id changes. From 1.21 on it is checked against the reports that Mojang's server can write; for older versions two independent sources have to agree, and a recording of a real server decides where they do not. The tables for Go and Java are generated from it.

Layouts are written by hand, only for the packets that Burrow reads or writes, with a branch where a version changed something.

## Packages

| Go | Does |
|---|---|
| `cmd/burrow` | start line, wiring |
| `internal/platform` | shared memory, child process, log, memory limits |
| `internal/domain` | values: keys, NBT, text, profiles, versions |
| `internal/api` | the two interfaces between proxy and plugins: `Host` (what the proxy asks) and `Core` (what plugins ask), and a `Host` without plugins |
| `internal/proto` | `wire`, `frame`, `crypt`, `table` (generated), `packet` (layouts) |
| `internal/auth` | session server, forwarding |
| `internal/leg` | one socket: reader, queue, slots, writers, back pressure |
| `internal/gate` | listener, PROXY protocol, limits, status, login of the client |
| `internal/session` | one player: states, chat line, switching, kicks, resource packs |
| `internal/proxy` | players, servers, fallback, built-in commands, query |
| `internal/host` | the JVM: start, lanes, events, notes |
| `internal/road` | filters, batches against lanes, comparing what came back |
| `internal/config`, `scan`, `console`, `cli`, `provision`, `update` | the side of the owner |
| `internal/testkit` | a backend, a client, transcripts |
| `tools` | generators, comparison with Velocity, load |

`session` and `host` never import each other. They meet in `api`, so that the proxy can be tested without Java and the host without a network. [A test](../internal/arch/arch_test.go) holds all of these borders, and a package that it does not know fails it.

| Java, in `host` | Does |
|---|---|
| `link` | memory, rings, generated records |
| `boot` | start, libraries, log |
| `core` | the API: events, tasks, commands, plugins, copies of the state, text, packets, channels |
| `names` | the thin classes under Velocity's names, and nothing else |
| `limbo` | the plugin `limboapi` |
| `probe` | a plugin that writes down what it sees, for comparing proxies |

## What comes from Gopher

[Gopher](https://github.com/sirin-interact/Gopher) has solved part of this for a server. About 7,200 lines can be taken with little change: shared memory, rings, child process, AES and key exchange, NBT, PROXY protocol, login limits, console, launcher. About 13,800 more are useful after cutting: start of the JVM, framing, encryption lanes, download of Java, command line, log, generator of the bridge.

It is copied, not imported. Go does not allow importing the `internal` packages of another module, and Gopher changes them daily. A folder with copied code has a file `UPSTREAM` with the source path, the commit and what was changed, and a script shows what has happened there since. When both have calmed down, a shared module can follow, encryption first.

**What does not fit is the way events cross.** Gopher's main channel is a baton between the tick and the server thread: one of the two runs at a time, answers come in the order of the questions, and the waiting side spins. That gives 0.2 to 0.4 µs per event, and it does not work with thousands of connections that wait for different plugins. The model for Burrow is Gopher's second channel, with many senders and numbered answers. Its cost without a tick has not been measured, so nobody should quote Gopher's numbers for Burrow.

## Tests

| | |
|---|---|
| Rules | one or more tests per [rule](#ten-rules), and the property test of the queue |
| Go alone | bots of our own and a stub backend, with a `Host` that follows a script |
| Java alone | the host with a stand-in for Go |
| Against Velocity | `probe` runs on a real Velocity and on Burrow, and both transcripts must be equal. Velocity is a black box: it is downloaded for the test, run, and never read |
| Against plugins | each published plugin runs on both proxies through the same scenes |
| Real clients | by hand for a release |

The published number comes from the run with plugins. Each one gets a grade:

- `same`: the transcripts of both proxies are equal
- `checked`: they differ, and somebody has looked at the difference and found it harmless
- `differs`: a fault of Burrow
- `broken there too`: does not start on Velocity, and does not count

Before the first number is published, Velocity runs against itself. One per cent is ten plugins, so the comparison must not report more than two false differences in a thousand.

Plugins are programs of strangers. They run on machines that hold nothing else, without secrets.

## Order of work

Every milestone ends with something that can be checked. The network, the host and the tests can be worked on side by side from the beginning. They meet at M2.

| | Contains | Done when |
|---|---|---|
| **M0 Ground** | The borders: `internal/api`, `burrow.idl`, `packets.tsv`, form of the transcripts. First copies from Gopher, stub backend, bot, probe. First measurements | The probe writes the same transcript twice on Velocity. Cost of an event and of a packet through the JVM is known |
| **M1 Proxy** | Minecraft 1.21.11 to 26.4.1, all kinds of forwarding, switching, kicks and fallback, status, `velocity.toml`. No plugins | Bots join, switch a thousand times and get kicked, online and offline. Unchanged frames arrive unchanged |
| **M2 First plugins**, alpha | JVM, events, players, commands, plugin messages, scan of the jars, the first names | LuckPerms, SkinsRestorer, Simple Voice Chat, a hub command: `same` as on Velocity |
| **M3 Whole API**, beta | The rest of the API, tab list, the run with all plugins. Minecraft from 1.20.2 | No method of the API is missing. At least 1,000 plugins were compared |
| **M4 Picks** | Channels, packet objects, `handlers.tsv` | TAB, Velocitab, VelocityScoreboardAPI, NexoProxy, InteractiveChat, ProAntiTab |
| **M5 All packets** | The road for ViaVersion and PacketEvents. Minecraft from 1.8 | Players of 1.8, 1.21.11 and 26.4.1 reach old and new backends through ViaVersion and ViaBackwards |
| **M6 Login and raw**, 1.0 | Login objects, raw bytes, connections that begin in the JVM, Minecraft 1.7, Forge, packages | Geyser with Floodgate, Sonar. The run shows at least 95 % |
| **M7 99 %** | LimboAPI, plugin managers, the last three, and whatever the run still shows | The run shows at least 99 % |

TAB comes before ViaVersion because packet objects need no change to the login and only few packets cross, so mistakes show up where they are cheap.

## What is not known yet

| | Question | If the answer is bad |
|---|---|---|
| 1 | What does an event cost on a lane, with 1, 100 and 10,000 connections waiting? | Other rules for waking, more lanes |
| 2 | What does a packet cost on its way through the JVM, with an empty pipeline and with real plugins? | Event loops read packets from rings of their own |
| 3 | How many goroutines, system calls and how much memory do 10,000 players need? | An event loop with epoll behind the interface of `leg` |
| 4 | Do real clients take the frames of a backend unchanged, whatever the thresholds are? | Frames below the threshold get a new head |
| 5 | Is every way of adding a netty handler noticed (rule 4)? | One class of netty is patched when Burrow is built |
| 6 | What does Velocity really do: order and threads of events, two jars with one id, the names in the pipeline, `--help`? | The transcript of the probe wins over this document |
| 7 | How much time does rule 7 add to a login through ViaVersion? | Registry packets of the configuration go in batches |
| 8 | Are the lists in `handlers.tsv` complete, and is ViaVersion always right when it says that it is idle? Burrow can keep such packets on the long road for a while and compare. | Wider lists, no shortcut |
| 9 | Should `ProxyServer.getVersion()` say `Velocity`? 348 plugins read the version. | - |

## What was not chosen

| | Why |
|---|---|
| Running the real Velocity behind Burrow for difficult plugins | It would reach 100 % at once, and nothing of Burrow would be used. |
| A JVM inside of the Go process | It needs cgo, and a crash of one takes the other with it. |
| Translating the plugins' bytecode to run without a JVM | They need the whole class library of Java. |
| Rewriting calls to the API into calls across the border | Getters are called thousands of times a second. |
| One switch "packet plugins: yes or no" for the whole proxy | One player with an old client would slow down everybody. |
| `splice` and `io_uring` | Encryption towards the client has to touch every byte anyway, and backends are not encrypted but almost always compressed or looked at. |
| Gate as a base | It is a good proxy in Go, but by its own words parts of it are a direct port of Velocity, whose licence is the GPL. |
