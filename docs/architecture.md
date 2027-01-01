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

**99 % of the published plugins that start on Velocity 4.4.2 work on Burrow**, measured in one automatic run that puts both proxies through the same scenes. The base is not "all plugins that exist", because Velocity itself no longer runs all of them: of 1,147 published plugins, 68 use members that 4.4.2 does not have any more, mostly since Adventure 5, or need a plugin that does. Some of them still start and only lose a function, so how large the base is will be known when Velocity has run them all.

[Compatibility](compatibility.md) has the survey behind that number. Its result decides most of this document: the public API alone is enough for 88 % of the plugins that fit 4.4.2, and the rest looks for internals of the proxy.

Speed and memory come second. Most packets only pass through, so passing one on has to be cheap. Speed is measured against Velocity 4.4.2 with the same traffic on the same machine.

## Two processes

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../.github/assets/overview-dark.svg">
  <img src="../.github/assets/overview-light.svg" alt="The Go process sits between the players and the backend servers and holds sockets, encryption, frames, login and switching. A JVM with the plugins is connected through shared memory. It sees events, and packets only if a plugin asks for them.">
</picture>

`burrow` is one Go program without cgo. It owns the sockets, ciphers, compression, protocol states, login, switching, limits, files and the console.

`java`, version 25 or newer, runs beside it when `plugins` holds a jar with a `velocity-plugin.json`. It owns everything a plugin touches: the plugins, events, permissions, scheduler, command tree and text. Without plugins there is no JVM.

With plugins the order of the start is fixed: load them, wait until all have handled `ProxyInitializeEvent`, open the listener, fire `ListenerBoundEvent`. As long as there are plugins but no JVM that has come this far, nobody is let in, neither at the start nor after a crash. Who waits longer than 20 s is turned away with a message.

The two processes share memory. When a plugin crashes the JVM, the Go process goes on: it disconnects the players with a message and starts the JVM again, see [When something goes wrong](#when-something-goes-wrong). The garbage collector of the JVM never stands between a player and a server, unless a plugin has put itself there.

## Four roads for a packet

Speed and compatibility both depend on which packets a plugin has to see.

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

**The pipeline of a leg lies between its socket and the session.** What comes from the socket goes through the handlers first, and the session sees only what comes out: behind ViaVersion, for example, in the version of the player. What goes to the socket passes the handlers last, packets that Burrow or the API makes included. A handler counts only for the flows whose methods it overrides: Velocitab's overrides only `write`, so the flow in stays direct. If there are several handlers, the one that needs most decides.

**A new leg may begin in the JVM.** ViaVersion, PacketEvents, Floodgate and Sonar replace the channel initialiser of a side. A flag in shared memory says so. Then Go sends `Open` for every new leg of that side, and neither reads nor writes a byte until the initialiser has run and the first `Road` has come back. If it does not come, the connection is closed, not let through.

A flow can change between direct, picks and all at any time between two packets. Raw is only possible from the first byte on, and can only be left before compression and encryption begin, so no cipher state ever moves between the processes. Who stays longer, for example a player whom Sonar is still checking, stays raw until the end, and the JVM does the compression and encryption for that leg.

Which packets a handler looks at stands in `host/handlers.tsv`: class of the handler, fingerprint of its instructions, packet kinds, tested version. An unknown handler gets everything. That is always right, only slower. ViaVersion's handlers have a row that says "ask": when client and backend speak the same version, ViaVersion itself reports that it has nothing to do, and the flow goes back to direct.

So the cost depends on the plugins. With LuckPerms and SkinsRestorer every packet stays in Go. With TAB a few kinds cross. With PacketEvents every packet between client and proxy does, and no claim about speed may hide that.

## The Go side

### Frames

A proxy for Velocity plugins has to read 18 of the 145 kinds of packets that a 26.4.1 server sends during play, and 14 of the 69 that a client sends. Everything else is passed on. So the unit of work is not the packet but the *run*: the longest row of frames in the read buffer that nobody wants to see.

1. The reader of a leg waits without a buffer. When there is something to read, it takes 32 KiB from a pool and reads.
2. It walks the frames. For each one it needs the length and the id. In a compressed frame the id is in the first bytes, so it inflates only those. In a recording of 237 large packets, 49 KB on average, that took 49 compressed bytes in the median and 3 µs, against 92 µs for the whole packet. For the 23 small ones among them, 1.5 KB on average, it was 3 µs against 8 µs (zlib from Python, so only the relation counts).
3. If the road of this flow wants the packet, it goes to the JVM, and the rest of this list holds for what comes back. For all others a table for protocol, state and direction says what to do with the id: `forward`, `watch` (forward, and give the session a copy), `take` (the session decides), `own` (ends here). A packet that a handler on the way out of the *other* leg wants ends a run too. So each leg has one table made of three: this one, its own filter, and the filter of the other leg's way out. It is made anew when one of them changes.
4. A run of `forward` frames goes to the other leg as one piece of memory, and from there through the cipher into one write.

**A frame that nobody changed is never compressed again.** A compressed frame from a backend may go to the client as it is, whatever the two thresholds are, as long as both legs have compression on: vanilla clients accept compressed packets below their threshold. In the other direction the frame must be uncompressed or at least as large as the threshold of the backend. This follows from the documentation and is one of the first things to try with real clients.

What comes from a client is little and not trusted. It is always inflated and checked.

### Goroutines

Each leg has a goroutine that reads. Writers are a few goroutines shared by all legs, because encrypting many connections at once is much faster: in Minecraft's AES-CFB8 every byte needs the result of the one before, so Gopher's assembly works on 16 connections in turn to keep the AES unit busy. On an i9-14900K that is 1,080 MB/s per core with 16 connections and 147 MB/s with one. Gopher fills these 16 places once per tick. A proxy has no tick, so a leg with something to send queues up, and a writer takes what is there.

A writer never waits for a socket, because it works for many legs. What the system does not take at once goes to a goroutine of that one leg, which waits 30 s at most and then ends the connection.

Login and switching have a goroutine of their own. The one that reads never waits for the answer to an event, see rule 6. For a packet that is with the JVM it may have to wait, see rule 7.

### Back pressure

The queue of a leg is the buffer, in both directions. When more than 128 KiB wait for a client, the reader of the backend stops until it is down to 32 KiB, and TCP tells the backend. The reader of a client stops in the same way for a slow backend. Packets that are with the JVM count with their slot, otherwise a handler that stands still would fill the memory of the JVM.

What plugins send on their own cannot be stopped like this. With 2 MiB in a queue that does not move, the client is disconnected.

### The queue and its slots

The outbound queue of a leg holds three things: bytes, *slots* and changes of format.

A slot keeps a place for something that is not there yet. A batch of packets goes to the JVM: slot. Later frames line up behind it, and when the batch returns it fills its place. After `start_configuration` nothing may be sent until the client answers: slot. A large packet is being compressed by somebody else: slot. An event handler that takes its time, or a packet handler that keeps a packet, holds up its player and nobody else. Only a packet handler that blocks its thread stops all players on the same event loop whose packets go through the JVM.

A change of format says that from here on frames are compressed or encrypted. It stands in the queue at its place, so a packet is always framed in the way that held when its turn came.

One mechanism for all of these means one property test: random filters, delays, switches and deaths of the JVM, numbered packets, and at the end every packet must have arrived once, in order, and in the right format.

## Between Go and Java

Both processes map the same memory. It is divided into *lanes*, each a pair of ring buffers.

- Lane 0 carries what belongs to no connection: start, settings, the list of servers, console, log, server list pings.
- A connection uses one other lane from its first to its last record, for everything: events, answers, changes of state, packets. So everything about one player has an order, by construction. With separate rings for events and packets a plugin could see the tab list of the new server while `getCurrentServer()` still says the old one.

There is one lane for connections if no plugin touches packets, otherwise half as many as the machine has threads, two at least and eight at most.

| Record | Direction | Meaning |
|---|---|---|
| `Event` | to Java | an event of the API; answered by `Return` with the same number. An exception in a handler is logged and the next handler runs, as on Velocity. `Error` means that the host itself has failed: Go then refuses, and never takes the default result, which for a login is "allowed" |
| `Call` | both | a question: run a command or complete one; connect a player or ping a server |
| `Note` | both | a change that needs no answer: a player joined, or is on another server now; disconnect this player, this is the new set of channels |
| `Open`, `Close` | both | a leg that plugins see; its end |
| `Packets` | both | a batch, with the phase it belongs to |
| `State` | both | protocol state, threshold, cipher of one flow, at its place between two packets |
| `Road` | to Go | the filter of one flow |
| `Mark` | both | comes back when everything before it is through |
| `Writable` | to Java | for `channel.isWritable()` |

Every record begins with 16 bytes: length (u32), kind (u8), flags (u8), method (u16), number of the question (u32), connection (u32). Connections are counted up and no number is used twice; with n lanes for connections, connection c uses lane 1 + c mod n. Bodies above 16 KiB are cut into pieces. The flags say whether more pieces follow, whether more records of the same turn of the event loop follow (rule 8), which leg is meant, and the direction.

What crosses is declared in `host/idl/burrow.idl`, and the code that packs and unpacks it is generated for both sides, as in Gopher.

**An event is answered when its future completes**, not when the handler returns. Velocity's `EventTask` and `Continuation` may finish minutes later on another thread, and no thread of ours waits for them. Go holds only what the event is about. While a chat message waits for a plugin, the player can walk.

**Events that nobody listens to stay in Go.** The JVM keeps one bit per event in shared memory. The same holds for plugin messages on channels that nobody has registered, and, as long as nobody listens to `CommandExecuteEvent`, for commands whose first word is not in the dispatcher of the JVM. Go has both sets. When a plugin registers something, the JVM raises a version number in shared memory in the same call, and then sends the new set on lane 0. While that number is ahead of the set that Go has, Go asks for every plugin message and every command.

**Getters do not cross.** In a proxy nothing stands still while a handler runs, so the JVM has its own copy of players, servers and settings, kept up to date by notes. `player.getUsername()` is a field access.

## Ten rules

They came out of trying to break earlier versions of this design. Each rule gets tests that carry its number, like `TestR4HookBeforeAnswer`.

**1. The reader of a lane runs no plugin code.** One Java thread per lane applies notes and hands events and packets on. It waits for nothing but the ring. VPacketEvents, for example, waits with `join()` inside of a packet handler; on the reader that would stop every player of the lane, and if it waits for an answer from Go, for ever.

**2. Handlers run on a pool without an upper limit**, as the API promises. With a limit, that many handlers waiting for a connection would leave no thread to tell them that it is there. What completes the futures of calls has an executor of its own. If a connection has a pipeline, its events first queue at its event loop, behind the packets that came before them, and go to the pool from there. Otherwise an event could overtake those packets.

**3. One connection, one order.** All records about a connection use its lane. What a handler does before it ends is in the ring before its answer.

**4. A new handler in the pipeline is known before `addBefore` returns.** A plugin adds its handler in `PostLoginEvent` and expects every packet after it. If the news came later than the answer to the event, Go would already have sent packets past it. netty asks the channel for its event loop while it adds a handler, on the same thread; our channel answers, looks at the pipeline and writes the `Road` record there. A handler that comes with an executor of its own does not ask the channel. Therefore the pipeline is looked at again before the answer to an event is written, after each batch, and once a second. That a handler has gone may be noticed late; this costs only speed.

**5. A slot has an owner, and a packet has a phase.** A slot belongs to a plugin (a batch that is with the JVM), to Go, or to whoever compresses. The silences belong to Go: after `start_configuration`, and since 26.4 also after `apply_options` and `login_finished`, until the client has acknowledged them. Nothing from the JVM may fill them.

A *phase* is the time between two changes of the protocol state of a flow, and every flow counts its phases. What comes from the JVM carries the number of the phase it was made in, and that decides where it goes, also when a plugin has made the packet on its own:

| Phase of the packet | Where it goes |
|---|---|
| that of the oldest slot that waits for a plugin | into this slot |
| that at the end of the queue, and no slot waits for a plugin | to the end of the queue |
| play, while the client is in the configuration | kept, 1 MiB at most, and sent when the client is back in the game |
| any other | dropped, counted, and logged once per plugin |

Without that, a title that a plugin sends during a switch would reach the client in the wrong state, and the client would disconnect.

**6. Reading and waiting are two goroutines.** While `LoginEvent` waits for a database, somebody has to notice that the client has gone, and to deliver an answer of the client that the plugin may be waiting for.

**7. Before play, one frame at a time.** In handshake, login and configuration the next frame is only taken from the buffer when the session has seen the one before and has set cipher, compression and state, because that frame may have changed them.

- Seen does not mean decided. If the frame starts an event, the reader does not wait for the answer: it puts up to 16 following frames aside, and hands on at once what a plugin may be waiting for (rule 6).
- On a leg that plugins see, the `Mark` behind the frame must have come back as well. Since 26.4 the moment at which compression begins differs between versions, and ViaVersion bridges the difference inside of the pipeline, where Go cannot see it. If only the `Mark` comes back, because a handler keeps or swallows the packet, the reader goes on.
- Handshake and login start go together, as real clients send them. Registry data and tags of the configuration may pass in runs when no handler wants them.

**8. The JVM may change the format of a leg.** ViaBackwards answers a 26.4 backend by itself and then sets the compression on the connection object. Everything that one turn of the event loop produces belongs together: its records carry the flag that more follow, and Go gives the leg to the writers only after the last one. Otherwise the answer could leave before the change.

**9. A record explains itself.** Where the JVM names a server it sends name, host and port, because a plugin may have registered that server a microsecond ago, or not at all: `createRawRegisteredServer` makes servers that are on no list.

**10. Whoever finishes a frame closes its slot.** The goroutine in Go that reads a lane puts each record at its place before it takes the next one: it stores a new filter, marks a disconnect, reserves the place of a packet in the queue. Only then may an answer that lies behind it wake somebody, or rule 3 would end at the border. The work is not done there: comparing with the original, framing and compressing is done by a goroutine of that leg. Otherwise one chunk of 49 KB would hold up the events of everybody on the lane. Packets that came back unchanged use their original frame.

Why nothing can wait in a circle:

| Who waits | For what | What that needs |
|---|---|---|
| reader of a leg | room in the queue of the other leg, where open slots count | that its socket takes bytes, and that the slot in front is closed, by a plugin or by the answer of the client. Each has a limit, 30 s for socket and plugin. Closing a leg wakes whoever waits for its queue |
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
| RSA key exchange, encryption begins at once | X25519 key exchange, nothing is encrypted yet |
| Mojang's session server | the same, then `apply_options`; encryption begins when the client has answered `options_applied` |
| `GameProfileRequestEvent`, `PermissionsSetupEvent`, `LoginEvent` | the same |
| compression begins at once | compression begins with `login_acknowledged` |
| `PostLoginEvent`, `PlayerChooseInitialServerEvent` | the same |

The table shows what Burrow sends to clients. As the client of a backend it must take more: from 26.4 on both `login_finished` and `apply_options` can carry the option for compression, and `apply_options` may come at any time in the login. ViaVersion makes one up when the backend is older than the player.

Towards the backend Burrow speaks all four kinds of forwarding of Velocity: none, legacy, BungeeGuard, and modern in its versions 1 to 4. Gopher reads legacy and modern forwarding and is the other side in the tests for these two. It always asks for version 4 and does not check the token of BungeeGuard, so BungeeGuard and the versions 1 to 3 need a backend of our own in `internal/testkit`.

### Switching

For clients from 1.20.2 on. At the first join, and when a fallback follows a failure after step 4, the client is already in the configuration. Then 3, 4 and 7 fall away, and the new leg is read after step 6.

| | |
|---:|---|
| 1 | `ServerPreConnectEvent`. The player goes on playing |
| 2 | Connect to the new backend and log in there. Until this is done a failure changes nothing for the player. After step 4 the player has no server any more: `KickedFromServerEvent`, then the fallback list, and the client stays in the configuration meanwhile |
| 3 | `PlayerEnterConfigurationEvent`, at most 5 s |
| 4 | In one step, under the lock of the client's queue: begin a new epoch, end an open bundle, send `start_configuration`, open a slot, begin a new phase. Then close the old leg. What the client still sends from the game before it acknowledges is dropped |
| 5 | Acknowledge the login at the new backend, and send it what the client has said only once: settings, brand, channels. Do not read from it yet. TCP keeps its data |
| 6 | `ServerConnectedEvent` |
| 7 | The client acknowledges. Close the slot, read the new leg |
| 8 | `PlayerConfigurationEvent` and `PlayerFinishConfigurationEvent` at the end of the configuration |
| 9 | The `login` packet of the new backend has passed, not only `finish_configuration`. Now send the packets that were kept, boss bars, header and footer. `ServerPostConnectEvent` |

In both tables the order of events follows the documentation of the API. What it does not say is to be recorded on a real Velocity with the probe plugin before this is written. In the login that is the place of compression and login success between `LoginEvent` and `PostLoginEvent`, and the moment from which a player is listed; in the switch the exact places of 5, 6 and 9.

Before 1.20.2 there is no configuration: the `login` packet of the new backend goes through, followed by one `respawn`, or two before 1.16, and Burrow takes back what the old server left: tab list, boss bars, titles.

The queue of the client takes packets only from the backend with the present epoch number. That keeps the old backend out, also what comes back from the pipeline of its leg after step 4. What already had a slot in the client's queue stands before `start_configuration` and still goes out, otherwise a bundle could lose its beginning or its end.

### Chat and plugin messages

Chat, commands and their acknowledgements wait in one line per player, because plugins answer whenever they like and signed chat must not change its order. Plugin messages have such a line for each direction, and cookies and resource packs one each. In the game other packets may overtake a line. In the configuration nothing may: what follows is put aside until the event is answered, otherwise a packet could arrive after `finish_configuration`, in the wrong state.

An unchanged message passes on with its original bytes. Since 1.19.1 a proxy can neither change nor drop a signed message without the client noticing. If a plugin tries it, the player is disconnected with a message, as on Velocity. A command that the proxy carries out itself may have brought acknowledgements with it. They are sent on alone as `chat_ack`, otherwise the count of the backend no longer fits.

## The plugin host

The host is written in plain Java against the unmodified `velocity-api` 4.4.2. No public member has been removed from that API since 3.0.1, so one version of it serves plugins for 3.x and 4.x. What does break some older ones is Adventure 5, which came with Velocity 4.0. They fail on Velocity 4.4.2 in the same way.

There are 55 interfaces with 234 abstract methods to implement, except the few that plugins implement themselves. On top come default methods that have to be overridden, and everything that players, servers and the console inherit from Adventure's `Audience`.

The host carries the libraries that plugins use without bringing their own, in the same versions as Velocity: Adventure, Guice, Brigadier, Configurate, Gson, SLF4J and Log4j, netty, Caffeine, fastutil and others. Not crumple, Velocity's natives, which are under the GPL. night-config is under the LGPL and stays an unmodified jar of its own.

**Class loading** is arranged as with `java -jar velocity.jar`: API, libraries and host lie on the class path, every plugin has a `URLClassLoader` of its own, and plugins see each other's classes.

**Events.** Order by priority, `EventTask`, `Continuation`, handlers for supertypes, Kotlin's adapters. Plugins also fire their own events, which never leave the JVM.

**Commands.** One live Brigadier dispatcher. CommandAPI and others put nodes straight into it, so the host watches its root instead of trusting `CommandManager.register`. The host encodes the nodes that a player may use, and Go splices them into the tree of the backend without decoding that. While the JVM runs, Burrow's own commands such as `/server` are nodes of this dispatcher as well, so permissions hold for them and plugins can replace them. Only what they do is a `Call` to Go.

**Text and packets for API calls are made in Java.** `player.sendMessage`, titles, tab list, boss bars: plugins register translations in the real Adventure, and packet plugins expect to see these packets in the pipeline. Go writes only its own few messages.

**The netty pipeline.** A leg that plugins see has a real netty channel without a socket, with the handler names of Velocity in their order. Plugins look them up by name.

### Internal names of the proxy

About one plugin in eight looks for something of the proxy that is not API, and a quarter of these go on without it. Often it is little: CommandAPI wants one private field, the Brigadier dispatcher of the command manager. Sometimes it is much: LimboAPI links to 230 members.

Burrow answers with classes of its own under these names. They are thin. Each declares only what a plugin has been seen to use and hands over to our code.

The objects that the API hands out are of exactly these classes, neither wrapped nor of a subclass nor a dynamic proxy, because plugins call `getClass().getDeclaredField(...)` on them. So the logic lies in abstract classes in `core`, and `core` gets the objects from a factory without knowing `names`. Fields that plugins write, such as the address of a player, are not final. The host reads them back and sends them to Go before the answer to the same event.

- Every class, field and method of this kind has a row in `host/names/names.tsv`: what it does here, which plugins need it, and where the name was seen. A test compares the file with the classes in both directions.
- The names come from what plugins refer to, and from lists of names and descriptors. **Nobody who works on Burrow reads the code of Velocity's proxy**, and no class of it is shipped. It is under the GPL, Burrow is under MIT. See [CONTRIBUTING](../CONTRIBUTING.md).
- An incomplete set of internal classes is worse than none: a plugin that finds the first one believes that the rest is there too. So jars are scanned before the JVM starts. A plugin that needs what Burrow does not have is refused with one line in the log that says what is missing. The owner can overrule that.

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
| tab list | the JVM, if a plugin uses it | otherwise nobody: the packets just pass. Only for clients before 1.20.2 Go keeps the ids of the entries, because it has to remove them at a switch |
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

Ids of packets change with almost every version, so nobody writes them by hand. `internal/proto/packets.tsv` has one line for each kind of packet that Burrow knows, per state and direction, with the versions in which its id changes. The tables for Go and Java are generated from it.

From 1.21 on it is checked against the reports that Mojang's server can write; whoever runs it accepts Mojang's EULA. For older versions the ids come from [minecraft-data](https://github.com/PrismarineJS/minecraft-data) and are compared with older revisions of the protocol pages on minecraft.wiki. Parts of minecraft-data come from that wiki, so the two can share a mistake: a recording of a real server decides where they differ, and samples are checked against one where they agree. The tables in the code of Velocity and Gate are not a source.

Layouts are written by hand, only for the packets that Burrow reads or writes, with a branch where a version changed something.

## Packages

| Go | Does |
|---|---|
| `cmd/burrow` | start line, wiring |
| `internal/platform` | shared memory, child process, sending on a socket without waiting, log, memory limits; the only place for `unsafe` besides `host/ring` and `crypt` |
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

`session` and `host` never import each other. They meet in `api`, so that the proxy can be tested without Java and the host without a network: `proxy` implements `Core`, `host` implements `Host`. In the same way `leg` declares an interface `Tap` for the packets that plugins see, and `road` implements it. `cmd/burrow` puts the parts together.

[A test](../internal/arch/arch_test.go) holds the borders: its table `rules` says which package may import which, and a package without a rule fails. `road` may use `internal/host/ring`, the ring buffers, and `internal/host/gen`, the generated records, but nothing else of `internal/host`.

The Java side is one Gradle build in the folder `host` at the root of the repository. It is not `internal/host`, the Go package that starts the JVM, and not `Host`, the interface in `internal/api`.

| In `host` | Does |
|---|---|
| `idl/burrow.idl` | declares what crosses; the code for both sides is generated from it |
| `handlers.tsv` | which packets the known netty handlers look at |
| `link` | memory, rings, generated records |
| `boot` | start, libraries, log |
| `core` | the API: events, tasks, commands, plugins, copies of the state, text, packets, channels |
| `names` | the thin classes under Velocity's names, and nothing else |
| `limbo` | the plugin `limboapi` |
| `probe` | a plugin that writes down what it sees, for comparing proxies |

## What comes from Gopher

[Gopher](https://github.com/sirin-interact/Gopher) has solved part of this for a server. About 7,200 lines can be taken with little change, about 13,800 more after cutting. The parts, as they are at commit `9ea227c1`:

| In Gopher | In Burrow | Change |
|---|---|---|
| `internal/platform/{shm,spin,proc,clock,buf,filesys,race}` | `internal/platform` | names only |
| `internal/domain/{key,nbt}`, `internal/domain/text/units.go` | `internal/domain` | names only; `wire` needs them |
| `internal/adapter/protocol/{crypt,wire,frame}` | `internal/proto` | without `wire/tags.go` and `frame/framer.go` |
| `internal/adapter/pluginhost/ring` | `internal/host/ring` | the head of a record also carries the connection |
| the other files of `internal/adapter/pluginhost`, without `mainline.go` | `internal/host` | cut: no tick, no main channel |
| `tools/bridgegen`, and the language of `bridge/idl/bridge.idl` | `tools`, `host/idl` | without items and worlds |
| `gopher.link` without `MainPort`, `gopher.boot.launch`, `gopher.boot.log`, all in `bridge/host` | `host/link`, `host/boot` | cut |
| `internal/adapter/network/{proxy,limit,gate}.go` | `internal/gate` | limits become settings |
| `internal/adapter/network/{flush,buffers}.go` | `internal/leg` | filled by any goroutine, not once per tick |
| `internal/adapter/network/{send_unix,send_windows}.go` | `internal/platform` | needs `unsafe` |
| `internal/adapter/{auth,console,cli,provision}`, `internal/platform/{log,mem}` | the packages of the same name | cut |

The first four rows belong to M0.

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

A *scene* is a script for bots, stub backends and console: two bots join, chat and switch, one leaves, the proxy stops. A *transcript* is what was seen meanwhile, one line per observation, in order for each actor, with times, ports, thread numbers and ids replaced. It could look like this (an example, not a recording):

```
alice  client   play/login
alice  plugin   ServerConnectedEvent server=lobby previous=- current=-
alice  stub     lobby brand=vanilla settings=en_us
```

`probe` listens to all 47 events of the API, as plain handlers, with `EventTask` and with `Continuation`, at several priorities, and calls the getters at fixed points. The transcripts of Velocity lie in `compat/transcripts/velocity-4.4.2`, so that everybody can look up the order of events.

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

### The pieces of M0

Each piece is one pull request or a few. "After" names what has to be merged before.

| | Piece | After |
|---:|---|---|
| 1 | The first copies from Gopher, see [the table above](#what-comes-from-gopher) | |
| 2 | `internal/api`: `Host`, `Core`, a `Host` without plugins, and one that follows a script for tests | |
| 3 | `internal/proto/packets.tsv` for 1.21.11 to 26.4.1 (protocols 774 to 779), its generator in `tools`, and `internal/proto/table` | |
| 4 | `internal/host/ring` with a small Java peer, and a benchmark that answers questions 1 and 2 of [What is not known yet](#what-is-not-known-yet) | 1 |
| 5 | `host` as a Gradle build, `host/idl/burrow.idl`, and the generator for Go and Java | 2, and 4, because its numbers may change the records |
| 6 | Stub backend and bot in `internal/testkit` | 1, 3 |
| 7 | `host/probe`, the form of the transcripts, and a tool that runs the probe on a real Velocity | the build of 5; the bot of 6, or Gopher's bots until it exists |

## What is not known yet

Questions 1, 2, 3, 5 and 6 belong to M0, question 4 to M1, the others to the milestone that needs them. Results go to `docs/measurements.md`, with machine, command and commit.

| | Question | If the answer is bad |
|---:|---|---|
| 1 | What does an event cost on a lane, with 1, 100 and 10,000 connections waiting? Bad: with one open event more than 50 µs in the median or 200 µs at the 99th percentile, or less than 200,000 records a second on one lane | Other rules for waking, more lanes |
| 2 | What does a packet cost on its way through the JVM, with an empty pipeline and with real plugins? Bad: handing it from the reader of the lane to the event loop takes more than a third of the total | Event loops read packets from rings of their own |
| 3 | How many goroutines, system calls and how much memory do 10,000 players need? Bad: more than 1.5 cores in Go's network poller and scheduler | An event loop with epoll behind the interface of `leg` |
| 4 | Do real clients take the frames of a backend unchanged, whatever the thresholds are? | Frames below the threshold get a new head |
| 5 | Is every way of adding a netty handler noticed (rule 4)? | One class of netty is patched when Burrow is built |
| 6 | What does Velocity really do: order and threads of events, two jars with one id, the names in the pipeline, `--help`? | The transcript of the probe wins over this document |
| 7 | How much time does rule 7 add to a login through ViaVersion? | Registry packets of the configuration go in batches |
| 8 | Are the lists in `handlers.tsv` complete, and is ViaVersion always right when it says that it is idle? Burrow can keep such packets on the long road for a while and compare. | Wider lists, no shortcut |
| 9 | Should `ProxyServer.getVersion().getName()` say `Velocity`? 348 plugins read that name | - |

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
