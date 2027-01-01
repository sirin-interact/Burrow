# Compatibility

What do published Velocity plugins need from a proxy? On 2027-01-01 we looked into all that we could get and wrote it down. The [architecture](architecture.md) follows from the result.

**Nothing was run for this.** The numbers say what has to exist before a plugin can work. They do not say that it then works, so read them as the most that can be reached. The real number will come from running the plugins on Velocity and on Burrow, see [Tests](architecture.md#tests).

## The survey

- All 1,014 projects for Velocity on Modrinth, all 480 on Hangar, and well-known ones from elsewhere, each in its newest version. Merged, that is 1,265 projects.
- 106 of them had no jar that could be used. 1,158 jars contain a `velocity-plugin.json`, and 1,147 of these can be loaded.
- A script read the class files: which classes, fields and methods the plugin refers to, which names it looks up by reflection, and the same for the libraries that it brings along. For 91 of the 121 plugins that reach into the proxy, somebody also followed the calls in the bytecode of the plugin.
- A second pass with other tools checked all jars again and 77 plugins one by one. It corrected nine.

Not included are paid plugins (JPremium, LiteBans, PremiumVanish, Triton), nLogin and VotingPlugin. 14 plugins hide their names or texts, so something may be missing there.

[plugins.csv](../compat/plugins.csv) has one line per plugin.

| Column | |
|---|---|
| `needs` | steps of the table below, those of required plugins included |
| `falls_back` | it looks for the inside of the proxy and goes on if there is none |
| `requires` | plugins that it requires |
| `fits_velocity_4_4_2` | `no` if it, or a plugin that it requires, uses something that Velocity 4.4.2 no longer has |
| `downloads` | on all platforms together, so a plugin for Paper and Velocity looks larger than it is here |
| `velocity_servers` | proxies that report it to bStats. Many plugins, LuckPerms, ViaVersion and Geyser among them, do not report |

## What 99 % means

68 of the 1,147 plugins do not fit Velocity 4.4.2 itself: 45 call something that is gone, 35 of them because of Adventure 5, and the others name insides that have been removed or depend on such a plugin. LimboAPI 1.2.0 is one of them.

The goal is 99 % of those that Velocity still runs. Today that is 1,069 of 1,079.

## Step by step

In the order in which they are built, each line with those above:

| Step | What Burrow has to offer | Plugins of 1,079 | Share | With more than 1,000 downloads | By proxies that use them |
|---|---|---:|---:|---:|---:|
| `api` | the public API and the libraries that Velocity carries | 949 | 88.0 % | 80.4 % | 46.1 % |
| `names` | some class names and private fields of the proxy, on our own objects | 992 | 91.9 % | 87.2 % | 72.5 % |
| `objects` | packets as objects, and the registry of packets | 1,010 | 93.6 % | 90.2 % | 89.6 % |
| `bytes` | packets as bytes in a netty pipeline | 1,043 | 96.7 % | 95.2 % | 90.6 % |
| `raw`, `login` | bytes of the socket; objects of a running login that plugins may change | 1,063 | 98.5 % | 97.9 % | 96.5 % |
| `manager` | the inside of plugin and event manager | 1,066 | 98.8 % | 98.5 % | 96.5 % |
| `limbo` | LimboAPI's interface | 1,068 | 98.98 % | 98.5 % | 96.5 % |

The last column counts installations that report to bStats. It is the reason why the first two steps after the API matter so much: SkinsRestorer alone runs on a quarter of the proxies that report, and needs one class name.

That leaves one plugin to 99 %, and eleven that need real parts of the proxy. Three of them are within reach and planned: Ambassador, Velocity Auto Reconnect and Play Protect. That makes 1,071, two more than the goal. There is not much room.

## Plugins that decide

| Plugin | Needs | What it does there |
|---|---|---|
| LuckPerms, Simple Voice Chat, MiniMOTD, Maintenance | `api` | |
| SkinsRestorer | `names` | asks whether the class `com.velocitypowered.proxy.Velocity` exists |
| CommandAPI | `names` | puts its commands into the private dispatcher of the command manager |
| TAB | `objects` | changes entries of the tab list on their way to the player |
| Velocitab, VelocityScoreboardAPI | `objects` | register packets of their own |
| ViaVersion, ViaBackwards | `bytes` | replace both channel initialisers and translate every packet, unless the versions are equal |
| PacketEvents | `bytes` | handlers on the side of the client. 5 plugins carry it, 16 require it |
| LibreLogin | `bytes` | reads an attribute that Floodgate has left on the channel |
| Floodgate | `login` | reads the handshake and changes the address of the player |
| Sonar | `raw`, `objects` | speaks the protocol itself until it trusts a player |
| LimboAuth, LimboFilter | `limbo`, `objects`, `login` | build on LimboAPI |
| Geyser | falls back | goes through a local connection if it cannot get into the proxy |

## The API in use

Most used events: `ProxyInitializeEvent` (1,088 plugins), `ProxyShutdownEvent` (573), `DisconnectEvent` (415), `PluginMessageEvent` (257), `PostLoginEvent` (255), `ServerConnectedEvent` (209), `LoginEvent` (179), `ServerPostConnectEvent` (160), `ServerPreConnectEvent` (152), `PlayerChatEvent` (139), `ProxyPingEvent` (124), `PreLoginEvent` (108).

Most used types: `ProxyServer` (1,072), `Player` (938), `CommandManager` (808), `CommandSource` (775), `CommandMeta` (645), `SimpleCommand` (614), `Scheduler` (614), `ServerInfo` (585), `EventManager` (582), `RegisteredServer` (572), `ServerConnection` (535).

Libraries that plugins expect without bringing them: SLF4J (990), Adventure (803), Gson (333), SnakeYAML (273), Guava (224), Brigadier (184), Configurate 4 (142), netty (127), and a dozen others.
