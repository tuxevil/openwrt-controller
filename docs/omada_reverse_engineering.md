# Omada reverse engineering for OpenWrtHub

## 1. Scope, sources, and hard rules

- Primary source: `docs/Omada_User_Guide_Full_AI.md`
- Secondary source: `docs/Omada_V6.2_Knowledge_Map.md`
- Product baseline: Omada SDN Controller V6.2 user guide, with platform notes for software controller, hardware controller, integrated gateway controller, and cloud-based controller.
- Reverse-engineering rule for OpenWrtHub redesign: every graph, metric, filter, quick action, state, and configuration parameter documented here is treated as a must-have unless product strategy explicitly decides otherwise later.
- Variability rule: Omada itself hides some functions by region, controller type, controller version, account role, and device model. Redesign must preserve capability gating.
- Capture rule: source markdown omits screenshots; "capturas estructuradas" below reconstruct layout, visible widgets, interactions, and data payloads from source text.

## 2. Product mental model

Omada is not one screen. It is a two-level operating system:

- `Global View`: org/controller plane. Manages sites, templates, global devices, accounts, firmware, security, SD-WAN, controller settings.
- `Site View`: per-site network plane. Manages dashboard, devices, clients, map, insights, logs, network config, device config, hotspot, tools, IntelliRecover.

Core entities:

- Controller / organization
- Site
- Site template
- Device template
- Gateway
- Switch
- Access point
- OLT / GPON AP
- Client
- Admin account / role / SAML group / cloud user
- WLAN group / SSID
- WAN / LAN / VLAN / network segment
- Portal
- VPN server / client / site-to-site tunnel
- ACL / URL filtering / application control / IDS/IPS policy
- Profile objects: groups, time ranges, rate limits, PPSK, RADIUS, LDAP, APN
- Webhook / Open API app / SAML connection
- Firmware upgrade rule
- SD-WAN group
- Cluster node

## 3. Shell and navigation map

### 3.1 Global shell

Top-right controls:

| Control | Purpose |
| --- | --- |
| Global Search | Find functions, devices, MAC addresses, device names |
| Refresh | Reload current page |
| Theme Settings | Light / dark / system theme |
| My Account | Account info, account settings, logout |
| More Settings | Feedback, About, Tutorial, Old UI Layout / New UI Layout |

Left navigation in `Global View`:

| Menu | What it exposes |
| --- | --- |
| Global/Site switcher | Jump between Global View and sites |
| Dashboard | Site list and site map, site status |
| Site Template | Site templates and device templates |
| Devices | Device inventory across all sites |
| Logs | Global logs and notification policy |
| Firmware | One-time, periodic, uploaded-firmware, rollback workflows |
| Security | Threat management, if supported devices exist |
| SD-WAN | Hub-spoke multi-site WAN overlay, if supported devices exist |
| Accounts | Roles, local/cloud users, account manager |
| Settings | Controller/system/integration/backup/migration/cloud settings |

Left navigation in `Site View`:

| Menu | What it exposes |
| --- | --- |
| Global/Site switcher | Jump back to global or another site |
| Dashboard | Overview, Topology, Wi-Fi, Clients, Traffic |
| Devices | Per-site device list, details, groups, config results |
| Clients | Wired/wireless client list and detail |
| Map | Heat Map, Device Map, Site Map |
| Insights | Application Analytics, Reports |
| Logs | Alerts, events, audit logs, notifications, remote logging |
| Network Config | Wired, wireless, auth, VPN, transmission, profiles, security |
| Device Config | Gateway, switch, AP specific settings |
| Hotspot | Dashboard, authorized clients, vouchers, local users, surveys, operators |
| Network Tools | Network check, packet capture, terminal, cable test, interference, remote access |
| IntelliRecover | PoE self-healing monitor |

## 4. Capturas estructuradas de pantallas clave

### 4.1 Global dashboard

Source: chapter `2.5` + `17.2.3` for site map behavior.

- Layout: site monitoring section, site management section, account settings section.
- Main data: site list, site status, quick launch, site map mode.
- Main actions: add site, copy site, import site, edit site, launch site, switch list/map.
- Main drill-down: launch site, bind map token, edit site location, import/export site.

### 4.2 Site dashboard > Overview

Source: chapter `17.1.1`, screenshot omitted `507 x 252`.

- Header tabs: `Overview`, `Topology`, `Wi-Fi`, `Clients`, `Traffic`.
- Global filters: `1D`, `1W`, `1M`.
- Widgets and cards:
  - Site Health Score gauge
  - 24h Site Health Trend grid
  - WAN speed test and historical results
  - Activity graph with internet activity vs client count
  - Network Overview widget with device counts / failures
  - Top 5 Clients by Traffic
  - Top 5 Apps by Traffic
  - AP Density
  - Channel Utilization
  - ISP Activity sidebar metrics
- Interactions:
  - hover graph points for exact timestamps
  - click `(i)` to see metric logic
  - `More` menus on widgets to open detailed lists
  - click degraded device counts to jump to device management
- Persistence behavior: workspace preferences, chart filters, and pagination persist.

### 4.3 Site dashboard > Topology

Source: chapter `17.1.2`, screenshots omitted `506 x 227`, `507 x 267`.

- Core canvas: tree/graph of physical and logical network links.
- Visual data:
  - device icons
  - client groups
  - port speeds / communication rates when traffic view is enabled
  - MLAG / VRRP / hierarchy relationships
- Controls:
  - expand/collapse branches
  - zoom / orientation switch / legend
  - root-node selection for third-party gateway cases
  - network filter by LAN and SSID
  - quick config area
- Quick config launchers:
  - Network Wizard
  - WLAN
  - Extend Mode
  - Port Reboot
  - Port Isolation
  - links to WLAN Optimization, VPN, ACL, Port Forwarding, Portal, IntelliRecover

### 4.4 Site dashboard > Wi-Fi

Source: chapter `17.1.3`, screenshot omitted `506 x 216`.

- Widget strip:
  - Clients with onboarding times (`<2s` to `>=10s` or failure)
  - Clients with RSSI distribution
  - Top 5 AP
  - Last 24h Wi-Fi Experience timeline
- Filters:
  - RSSI by `2.4 GHz`, `5 GHz`, `6 GHz`
- Use cases:
  - detect onboarding latency
  - see weak-signal population
  - identify overloaded APs
  - replay wireless-quality history

### 4.5 Site dashboard > Clients

Source: chapter `17.1.4`, screenshot omitted `506 x 245`.

- Summary widgets:
  - active client total
  - wired vs wireless split
  - Top 5 Clients by Uptime
  - Client Trend: health or association activities
  - Distribution by band / SSID
- Main use: client health, mix, persistence, and load shape.

### 4.6 Site dashboard > Traffic

Source: chapter `17.1.5`, screenshot omitted `506 x 269`.

- Primary views: `Distribution`, `Tx&Rx`, `Clients`
- Secondary filters: `Application`, `Clients`, `Categories`
- Policy shortcuts: `Allow Apps`, `Block Apps`
- Table controls: pagination and rows-per-page
- Intended usage: identify app-heavy traffic, client-heavy traffic, wired/wireless distribution.

### 4.7 Devices list

Source: chapter `14.1`, screenshot omitted `506 x 191`.

- Top summary bar: device counts by type and health.
- Main grid:
  - status
  - health
  - customizable columns
  - search + tab filters
  - row actions
- Row quick actions:
  - check firmware
  - adopt
  - locate / flash LEDs
  - reboot
  - upgrade
  - show running configuration
  - convert main AP to client AP
  - move bridge group APs to another site
- Batch actions:
  - Batch Adopt
  - Batch Config
  - Batch Activate (cloud)
  - Batch Unbind (cloud)

### 4.8 Device detail

Source: chapter `14.2`, screenshots omitted `506 x 244`, `459 x 232`.

- Split model:
  - Properties window for quick facts and fast actions
  - Device Management window for multi-tab deep management
- Quick operations:
  - Custom Upgrade
  - Copy Configuration
  - Download Device Info
  - Move to Site
  - Force Provision
  - Forget This Device
  - IntelliRecover
  - ISP Upgrade
- Network tools:
  - Network Check
  - Terminal
  - Cable Test
  - Packet Capture
  - Link Speed Test

### 4.9 Clients list and client detail

Source: chapter `15.1` and `15.2`.

- Client list:
  - tabs: `Online`, `Offline`, `Blocked`, `All`
  - filters by status, SSID, network, AP/port
  - row actions: block, forget, authorize, unauthorize, reconnect, locate by switch-port LED
- Client detail tabs:
  - Overview
  - Statistics (DPI traffic)
  - Connection Logs
  - Tools
  - Config
- Config controls:
  - client name
  - rate limit
  - lock to wireless device
  - fixed IP address

### 4.10 Map surfaces

Source: chapter `17.2`.

- `Heat Map`:
  - upload building/floor image or DXF
  - set scale
  - drag wireless devices
  - draw walls / obstacles
  - define default height and displayed info
  - simulate coverage
  - export network coverage report
- `Device Map`:
  - needs Mapbox token
  - drag unplaced devices to map
  - search by category / keyword / address
  - edit/remove device location
  - click device for info/settings
- `Site Map`:
  - needs Mapbox token
  - drag unplaced sites to map
  - right-click map to add site
  - edit/remove site location
  - click site to view info and launch

### 4.11 Logs surface

Source: chapter `17.4`.

- Tabs:
  - Alerts
  - Events
  - Audit Logs
  - notification settings
  - advanced / remote logging
- Taxonomy:
  - occurred hierarchy: controller vs site
  - notification type: event vs alert
  - severities: critical, error, warning, info
  - content type: operation, system, device, client
- Actions:
  - export CSV/XLSX
  - filter
  - switch table/graph view
  - resolve
  - batch resolve
  - batch delete
  - webhook notification
  - email notification

### 4.12 Hotspot surface

Source: chapter `15.3`.

- Tabs:
  - Dashboard
  - Authorized Clients
  - Vouchers
  - Local Users
  - Form Auth Data
  - Operators
- Key operations:
  - extend voucher validity
  - disconnect authorized clients
  - clear expired vouchers
  - print/export vouchers
  - import/export local users
  - publish surveys
  - create hotspot-only operator accounts

### 4.13 IntelliRecover

Source: chapter `17.6`.

- Input set: PoE switch + directly powered AP/security device/client.
- List model: monitored objects plus per-row manual PoE-port reboot.
- Global settings:
  - Auto Reboot Timeout (`5-30 min`)
  - Retry Interval (`5-30 min`)
  - Max Retry Times (`3-10`)
- Output: automated PoE power-cycle and log generation when monitored endpoint goes offline.

### 4.14 Firmware / SD-WAN / MSP / Cluster

- `Firmware`:
  - overview of channels, schedules, logs, rollback
  - one-time rule creation, periodic rule creation, uploaded firmware, rollback window
- `SD-WAN`:
  - group wizard with topology/list/map views
  - hub/spoke selection
  - spoke-spoke optimization
  - WAN and network segment assignment
- `MSP`:
  - customer list, add/copy/import customer, per-customer launch
- `Cluster`:
  - hot-standby and distributed setup surfaces
  - node IP/hostname, key, device-management ports, generated properties file

## 5. Deep functionality map

### 5.1 Bootstrap and operating model

What Omada lets an operator do before day-2 operations:

- deploy `Software Controller`, `Hardware Controller`, `Integrated Gateway (Controller)`, or `Cloud-Based Controller`
- create sites from scratch, copy existing site, import site from another controller
- create site templates and device templates
- adopt devices manually, by auto-find, or by CSV import
- bridge controller-to-device communication across same LAN, cross-subnet, cross-VLAN, or cross-LAN using port forwarding or VPN
- discover devices through:
  - Controller Inform URL
  - Discovery Utility
  - DHCP Option 138
- manage cloud-based adoption readiness through `Cloud-Based Controller Management`

Operational distinctions that redesign must preserve:

- device discovery and device adoption are different steps
- `Global View` and `Site View` do not share the same authority or consequence
- templates are first-class management objects, not just copied settings
- site import/migration and controller migration are explicit workflows

### 5.2 Global controller settings (`Settings`)

#### 5.2.1 System Settings

| Subsection | Capability / parameters |
| --- | --- |
| Controller Status | Controller Name, MAC Address, System Time, Uptime |
| Controller Updates | Join Early Access Program, Release Channel, Controller Version, Check for Updates, Controller Update Notification |
| HTTPS Certificate | File Format, SSL Certificate, keystore/private-key handling, PEM/JKS/PFX support, restart requirement |
| System Logging | Logging Level Type, Manager Logs, Client Info Logs, Network Monitoring Logs, System Setting Logs, Account Logs, Log-related Operation Logs, Others |
| Access Config | Controller Hostname/IP, Auto Refresh IP, HTTPS Port for Controller Management, HTTP Port for Controller Management, Portal URL, HTTP redirect to HTTPS for Portal, HTTPS Port for Upgrade, HTTPS Port for Portal, HTTP Port for Portal, Device Management |

#### 5.2.2 Controller Settings

| Subsection | Capability / parameters |
| --- | --- |
| General Settings | Controller Name, Country/Region, Time Zone, Daylight Saving Time, Time Offset, Starts On, Ends On |
| Services | Client Idle Threshold, Device Web HTTP Access, Device Web HTTPS Access, Client Recognition |
| MSP Mode | Convert Users, Convert All Users to (`MSP Admin` / `MSP Viewer`) |
| User Experience Program | opt-in telemetry / product-improvement participation |

#### 5.2.3 UI and data retention

| Subsection | Capability / parameters |
| --- | --- |
| UI Interaction | MAC Display Format, Devices Update Notification |
| History Data Retention | Connected Client, Client Recognition, Client Health, Client History Retention, Data Trend Retention, Client History, Client Trend, Time Series with 5 Minutes Granularity, Time Series with Hourly Granularity, Time Series with Daily Granularity, Time Series with Weekly Granularity, Portal Authentication Records, Log, Interference Detection |

#### 5.2.4 Server Settings

| Subsection | Capability / parameters |
| --- | --- |
| Mail Server | SMTP, Port, SSL, Authentication, Username, Authorization Code, Sender Email, Test Email |
| Built-in RADIUS | Built-in RADIUS status, Server Address Type, Secret, Authentication Port, Enable Tunneled Reply, Require Message-Authenticator, Limit Proxy-State, SSL Certificate, File Format, Download Root CA |
| Radius Proxy Server | Status, Authentication Port, Require Message-Authenticator, Limit Proxy-State |

#### 5.2.5 Account Security and integrations

| Subsection | Capability / parameters |
| --- | --- |
| Two-Factor Authentication | 2FA enablement for account security |
| Controller IP Access Rules | Type, IP Addresses, Description |
| Open API | App Name, Access Mode, Redirect URL (authorization code mode), client-mode role, Site Privileges, OAuth tokens, refresh flow |
| Webhooks | Name, Shared Secret, URL, Payload Template, Retry Policy, connectivity test, dispatch logs |
| SAML SSO | SAML User Group Name, Valid Period, Role, Site Privileges, IdP metadata, Identity Provider Name, Description, Configuration Method |

#### 5.2.6 Maintenance, migration, export, cloud

| Subsection | Capability / parameters |
| --- | --- |
| Restore | import backup and replace current configuration/data |
| Backup | Backup Contents, Retained Data Backup, Export |
| Backup Schedule | Occurrence, Backup Contents, Retained Data Backup, Storage, Saving Path, Maximum Number of Files, Type, Server Hostname/IP, Port, FTP Username, FTP Password, SFTP Username, SFTP Password, SCP Username, SCP Password, File Path |
| Site Migration | export site, import into target controller, migrate devices, forget old devices |
| Controller Migration | export controller, restore on target controller, migrate devices |
| Export Data | Export List, Mode, Format |
| Export for Support | Export Running Logs, Export Configuration Data |
| Auto Send Data to Email | Data Content, Report Name, Report Type, Occurrence, Send to |
| Cloud Access | enable cloud access, bind TP-Link ID, cloud launch through portal |

### 5.3 Site-level general settings (`Network Config > General Settings`)

| Subsection | Capability / parameters |
| --- | --- |
| Site Configuration | Site Name, Application Scenario, Country/Region, Time Zone, Network Time Protocol, Daylight Saving Time, Time Offset, Starts On, Ends On, Longitude, Latitude, Address, Inform URL |
| General Config | LED, Remember Device, LLDP, Portal Logout Domain, Automatic Gateway Detection |
| Wireless Features | Mesh, Auto Failover, Connectivity Detection, Full-Sector DFS, EAP LLDP, Fast Roaming, Non-Stick Roaming, Ping-Pong Roaming Suppression, AI Roaming, Band Steering, Multicast/Broadcast Rate Limit, Management Frame Control |
| Management Frame Control details | Beacon Interval, DTIM Period, RTS Threshold, Airtime Fairness, Probe Response Maximum Retransmission, Probe Response Threshold |
| Device Account | Username / Password for adopted devices |
| Auto Send Data to Email | Send Email, Data Content, Report Name, Report Type, Occurrence, Send To Email Address |
| SSH | SSH Server Port, Layer 3 Accessibility |
| Reboot Schedule | Name, Status, Occurrence, Devices List |
| Port Schedule | Name, Status, Type, Time Range, Devices List |
| mDNS | Name, Status, Device Type, Bonjour Service, Services Network - VLAN, Client Network - VLAN, Services Network - Network, Client Network - Network |
| Bonjour Service | Service Name, Service ID |
| SNMP | SNMPv1 & SNMPv2c, Community String, SNMPv3, Username, Password |

#### 5.3.1 VoIP settings

| Subsection | Capability / parameters |
| --- | --- |
| Provider / call settings | Profile Name, Telephony Provider, Registrar Address, Registrar Port, SIP Proxy, SIP Proxy Port, Outbound Proxy, Outbound Proxy Port, Register via Outbound Proxy |
| Call Blocking | Profile Name, Incoming Calls Blocking, Incoming Calls Blocking Type, Outgoing Calls Blocking |
| VoIP Devices / phone behavior | Number for Outgoing Calls, Number for Incoming Calls, VAD Support, Speaker Gain, Mic Gain, Call Blocking, Blocking Profile, Digit Map Profile, Locale Selection, DSCP for SIP / RTP, DTMF Relay Setting, Registry Expiration Time, Registry Retry Interval, T.38 Support, End with `#` |
| Phone Number inventory | PHONE NUMBER, USERNAME, PASSWORD, PROVIDER PROFILE, DEVICE MAC, STATUS, ACTION |
| Telephone Book | First Name / Last Name, Private Phone Number, Work Phone Number, Mobile Phone Number, Speed Dial Number Type, Speed Dial Number |
| Emergency Number Settings | Emergency Number, No Operation Time |
| Voice Mail | No Answer Time, Remote Access to Voice Mail, Remote Access PIN, Store Voice Mail in USB, Greeting for Voice Mail, Default Greeting, Voice Mail Duration |

#### 5.3.2 CLI configuration

| Scope | Capability / parameters |
| --- | --- |
| Site CLI | Name, Description, CLI, Import CLI from Device, Import CLI from File |
| Device CLI | Name, Description, CLI with variables `%x%`, Import CLI from Device, Import CLI from File |
| Model CLI | Name, Description, CLI with variables, Import CLI from Device, Import CLI from File |

Important CLI behaviors:

- GUI, Site CLI, and Device CLI can conflict.
- Apply order after adoption or full reprovision: `GUI -> Site CLI -> Device CLI`.
- Profiles become uneditable after activation.
- Deleting a CLI profile does not undo live config; `no` commands are required.
- Prohibited/unsafe areas include user credentials, VLAN, SDM profile, reboot/reset/upgrade/import/export, and other controller-management-sensitive commands.

### 5.4 Wired networks (`Network Config > Network Settings > WAN/LAN`)

#### 5.4.1 Internet / WAN

| Flow | Capability / parameters |
| --- | --- |
| WAN mode | Gateway Model, Online Detection Interval |
| Virtual WAN | Name, WAN Interface, MAC Address |
| WAN connection base info | Description, Location, ISP, DSL Modulation Type |
| USB modem WAN | USB Modem, Config Type, Location, Mobile ISP, SIM/UIM PIN, Connection Mode, Authentication Mode, MTU Size, custom DNS, USB 3.0 Interference Reduction |
| IPv4 Dynamic | Unicast DHCP, Primary DNS Server, Secondary DNS Server, Host Name, MTU, VLAN ID, VLAN Priority, WAN IP Alias |
| IPv4 Static | IP Address, Subnet Mask, Default Gateway, Primary DNS Server, Secondary DNS Server, MTU, VLAN ID, VLAN Priority, WAN IP Alias |
| IPv4 PPPoE | Username, Password, Get IP address from ISP, Primary DNS Server, Secondary DNS Server, Connection Mode, Redial Interval, Service Name, MTU, MRU, MSS Clamping, VLAN ID, VLAN Priority |
| IPv4 L2TP | Username, Password, VPN Server / Domain Name, Get IP address from ISP, Primary DNS Server, Secondary DNS Server, Connection Mode, Redial Interval, MTU, MSS Clamping, VLAN ID, VLAN Priority |
| IPv4 PPTP | Username, Password, VPN Server / Domain Name, Get IP address from ISP, Primary DNS Server, Secondary DNS Server, Connection Mode, Redial Interval, MTU, MSS Clamping, VLAN ID, VLAN Priority, Secondary Connection |
| IPv4 MAP-E | VLAN ID, VLAN Priority |
| IPv4 DS-Lite | DS-Lite, VLAN ID, VLAN Priority |
| IPv6 Dynamic | Get IPv6 Address, Prefix Delegation, Prefix Delegation Size, DNS Address |
| IPv6 Static | IPv6 Address, Prefix Length, Default Gateway, Primary DNS Server, Secondary DNS Server |
| IPv6 PPPoE | Share same PPPoE session with IPv4, Username, Password, Get IPv6 Address, Prefix Delegation, Prefix Delegation Size, DNS Address |
| Load Balancing | Load Balancing Weight, Application Optimized Routing, Link Backup, Recover Mode, Primary WAN, Backup WAN, Failover Mode |
| Speed Test Scheduling | Schedule, Daily, Weekly, Monthly |

#### 5.4.2 LAN networks

| Scope | Capability / parameters |
| --- | --- |
| Common LAN definition | Name, VLAN Type |
| Gateway-backed LAN | VLAN, Gateway/Subnet, DHCP Server, DHCP Range |
| Gateway advanced settings | DNS Server, Default Gateway, Lease Time, ARP Detection, Domain Name, Isolate Network, Snooping, DHCP Next Server, Legal DHCP Servers, Legal DHCPv6 Servers, DHCP L2 Relay |
| Gateway advanced DHCP options | Option 2, Option 42, Option 44, Option 60, Option 66, Option 67, Option 138, Option 252 |
| Gateway IPv6 DHCP/RA | IPv6 Interface Type, Gateway/Subnet, DHCP Range, Lease Time, DNS Server, RA Priority, RA Valid Lifetime, RA Preferred Lifetime, Prefix, Address Prefix, IPv6 Prefix Delegation Interface |
| Switch-backed LAN | VLAN, IP Address Mode, IP Address/Subnet, DHCP Mode, DHCP Range, DNS Server, Default Gateway, Lease Time |
| Switch advanced settings | QoS Queue, Snooping, Legal DHCP Servers, Legal DHCPv6 Servers, DHCP L2 Relay, DHCP Option 138 |
| External Device network | VLAN Type, VLAN, QoS Queue, Snooping |
| No device / logical only | VLAN Type, VLAN, QoS Queue |
| Recommended extras | Port Isolation, Flow Control, Add Port Labels for selected switch ports |

#### 5.4.3 Multicast snooping, isolation, LAN DNS

| Subsection | Capability / parameters |
| --- | --- |
| Multicast Snooping | Name, Snooping Network, Protocol, Unknown Multicast, Flood Known Protocols, Querier, Manual Router Port, Report Suppression, Member Port Aging Time, Router Port Aging Time, Leave Time |
| Network Isolation | isolate selected networks from one another |
| LAN DNS | Profile Name, Status, Domain Name, Alias Domain Name, Type, IP Address, TTL, IPv6 Address, Apply To LAN, CNAME, DNS Server |

### 5.5 Wireless networks (`Network Config > Network Settings > WLAN`)

#### 5.5.1 Basic WLAN creation

| Scope | Capability / parameters |
| --- | --- |
| WLAN Group | create/edit/delete group, copy all SSIDs from existing group |
| SSID basics | Network Name (SSID), Device Type, Band, Guest Network, Security |
| Open security | OWE / Enhanced Open |
| WPA-Personal | Security Key |
| WPA-Enterprise | RADIUS Profile, NAS ID |
| PPSK without RADIUS | PPSK Profile |
| PPSK with RADIUS | RADIUS Profile, Authentication type, NAS ID, MAC Address Format |

#### 5.5.2 Advanced WLAN settings

| Subsection | Capability / parameters |
| --- | --- |
| Advanced Settings | EoGRE Tunnel, SSID Broadcast, Prohibit Wi-Fi Sharing, VLAN, WPA Mode, MLO, PMF, Group Key Update Period, 802.11r, Client Rate Limit Profile, SSID Rate Limit Profile |
| Hotspot 2.0 / 802.11u | Network Type, PLMN ID, Roaming Consortium OI, Operator Domain, Operator Friendly Name, DGAF Disable, HESSID, Internet reachability, Network Availability IPv4, Network Availability IPv6, Venue Info, Venue Name, NAI Realm list |
| WLAN Schedule | Action (`Radio On` / `Radio Off`), Time Range |
| 802.11 Rate Control | per-band minimum rate slider, Disable CCK Rates, Require Clients to Use Rates at or Above Specified Value, Send Beacons at 1 Mbps / 6 Mbps |
| MAC Filtering | Policy (`Allow List` / `Deny List`), MAC Address List / MAC Group |
| Multicast/Broadcast Management | Multicast-to-Unicast Conversion, ARP-to-Unicast Conversion, Multicast Filtering, Filtering Protocols, MAC Group |
| DHCP Option 82 | DHCP Option 82, DHCP Option 82 Format, DHCP Option 82 Delimiter, Circuit-ID, Remote-ID |
| WLAN Optimization | manual optimization, optimization adjustment, global optimization, view details, apply previous settings, optimization history |
| Optimization config | Mode, Automatic Channel Optimization, Automatic Band Optimization, Automatic Channel Width Optimization, Automatic Power Optimization, Power Range, Power Threshold, Channel Width Selection, Excluded 5 GHz Channels |
| Auto optimization | Mode (`Disabled` / `Adaptive`) |
| Excluded APs | AP exclusion list, automatic exclusion for mesh and unsupported firmware |

### 5.6 Network authentication (`Network Config > Authentication`)

#### 5.6.1 Portal

Portal scope:

- works on SSIDs and LAN networks
- AP authenticates wireless portal clients
- gateway authenticates wired portal clients
- portal can combine with access-control policy

Portal types:

- No Authentication
- Simple Password
- Hotspot: Voucher, Local User, SMS, RADIUS, Form Auth
- RADIUS Server
- External LDAP Server
- External Portal Server
- Google OAuth

| Subsection | Capability / parameters |
| --- | --- |
| Portal base | Portal Name, target SSIDs/LANs, HTTPS Redirection, Landing Page, Portal URL |
| No Authentication | Authentication Timeout, Daily Limit |
| Simple Password | Password, Authentication Timeout |
| SMS Portal | Twilio SID, Auth Token, Operating Phone Number, Maximum User Numbers, Authentication Timeout, Preset Country Code |
| RADIUS Portal | Authentication Timeout, RADIUS Profile, Portal Logout, NAS ID, Disconnected Requests, Receiver Port, Status |
| Form Auth | Survey Name, Duration, question builder, preview, publish |
| RADIUS Server portal mode | Authentication Timeout, RADIUS Profile, NAS ID, Disconnected Requests, Receiver Port, Status, Authentication Mode, Portal Customization (`Local Web Portal` / `External Web Portal`) |
| External LDAP Server | Authentication Timeout, LDAP Profile, Portal Customization |
| External Portal Server | Custom Portal Server URL/IP |
| Google | Authentication Timeout, Client ID, Client Secret |
| Access Control | Pre-Authentication Access, Pre-Authentication Access List, Authentication-Free Policy, Authentication-Free Client List |

Portal page customization:

| Visual area | Capability / parameters |
| --- | --- |
| Background | background from library / solid color / upload, unified image toggle, background mask |
| Logo | Logo, Logo Image, Logo Size, Logo Position |
| Text | Welcome Title, Description Text, Terms of Service, Copyright |
| Form container | Container type, container color, background blur, Input Box Color, Input Text Color, Stroke Color, Corner Radius, Input Box Position, Button Text, Form Auth Button Text, Button Color, Button Text Color, Default Language, Multiple Languages, Show Redirection Countdown After Authorization |
| Advertisements | Enable Advertisements, Images, Image Carousel Interval, Advertisement Duration, Allow Users to Skip the Advertisements |

#### 5.6.2 802.1X and MAC auth

| Subsection | Capability / parameters |
| --- | --- |
| Switch 802.1X | NAS ID, Authentication Protocol (`PAP` / `EAP`), Authentication Type (`Port Based` / `MAC Based`), VLAN Assignment, Guest VLAN, MAB Auth Format, port selection for 802.1X / MAB / Both |
| EAP 802.1X | enablement, RADIUS Profile, MAC Address Format, port selection |
| MAC-Based Authentication | SSID, RADIUS Profile, NAS ID, MAC-Based Authentication Fallback, MAC Address Format, Empty Password |

### 5.7 VPN networks (`Network Config > VPN`)

| Area | Capability / parameters |
| --- | --- |
| VPN overview | IPsec, PPTP, L2TP, OpenVPN, WireGuard, SSL VPN, Site-to-Site, Client-to-Site |
| WireGuard server | Name, Status, Interface, Service Port, Local Network Type, Private Key, Public Key |
| WireGuard server clients | Name, Authorization, Interface IP, Public Key, Preshared Key, Allowed Address, Custom Server, IP Pool Type, IP Pool, MTU, Persistent Keepalive, DNS Server, Primary/Secondary DNS Server |
| OpenVPN server | Name, Status, Interface, Account Password, Authentication Mode, Service Port, Local Network Type, VPN User, Tunnel Mode, IP Pool, Primary DNS Server, Secondary DNS Server, Change UDP Protocol to TCP |
| IPsec VPN server | Name, Status, Interface, Remote Host, Local Network Type, Pre-Shared Key, IP Pool, Primary DNS Server, Secondary DNS Server, Phase-1 Settings, Internet Key Exchange Version, Proposal, Exchange Mode, Negotiation Mode, Local ID Type, Local ID, Remote ID Type, Remote ID, SA Lifetime, DPD, DPD Interval, Phase-2 Settings, Encapsulation |
| SSL VPN server | VPN server config, Resource Management, User Group, User List, Locked Out User |
| L2TP server | required server parameters |
| PPTP server | required server parameters |
| VPN client modes | L2TP client, PPTP client, WireGuard client, OpenVPN client |
| VPN user management | user objects for VPN access |
| Site-to-Site | Auto IPsec, Manual IPsec, Auto WireGuard, Manual WireGuard |
| Auto WireGuard | Name, Status, Mode, Remote Site |
| Manual WireGuard local | Name, Status, Mode, MTU, Listen on Port, Local Network Type, Private Key, Public Key |
| Manual WireGuard peer | Name, Status, Endpoint, Endpoint Port, Allowed Address, Persistent Keepalive, Comment, Public Key, Pre-Shared Key |

VPN status tables and metrics:

- OpenVPN / SSL / L2TP / PPTP status: `NAME`, `IP POOL`, `SERVER ADDRESS`, `PORT`, `ACTIVE CLIENTS`, `CLIENTS`, `USER`, `INTERFACE`, `LOCAL IP`, `REMOTE LOCAL IP`, `DNS`, `DOWNLOAD PKTS`, `DOWNLOAD BYTES`, `UPLOAD PKTS`, `UPLOAD BYTES`, `UPTIME`
- IPsec status: `ACTION`, `NAME`, `SPI`, `DIRECTION`, `TUNNEL ID`, `DATA FLOW`, `PROTOCOL`, `AH AUTHENTICATION`, `ESP AUTHENTICATION`, `ESP ENCRYPTION`
- User login status: `USERNAME`, `LOGIN IP`, `VIRTUAL IP`, `LOGIN TIME`, `STATISTICS`
- WireGuard status: `NAME`, `REMOTE SERVER`, `LISTEN PORT`, `SERVER`, `INTERFACE`, `TUNNEL`, `REMOTE LOCAL IP`, `DNS`, `PEER CONNECTED/DISCONNECTED`, `PEERS`

### 5.8 Transmission settings (`Network Config > Transmission`)

| Subsection | Capability / parameters |
| --- | --- |
| Static Route | Name, Status, Destination IP/Subnet, Route Type, Metric |
| Policy Routing | Name, Status, Protocols, WAN |
| Port Forwarding | Name, Status, Source IP, Interface, DMZ, Source Port, Destination IP, Destination Port, Protocol |
| ALG | FTP ALG, FTP Signaling Ports, SIP, SIP ALG, SIP Signaling Ports, TCP, UDP, Restrict Peer to Peer Signaling Connection, Restrict Peer to Peer Media Connection, SIP Signaling Inactivity Timeout, SIP Media Inactivity Timeout |
| One-to-One NAT | Name, Status, Interface, Original IP, Translated IP, DMZ Forwarding, Description |
| Disable NAT | Name, Status, Interface, LAN, Description |
| DHCP Reservation | Network, Server Device, MAC Address, Name, IP Address, Description, Status, Advanced DHCP Options, Export to IP-MAC Binding, Server Type, Server MAC, Server Stack Name |
| Bandwidth Control | Name, Status, Source Type, WAN, Upstream Bandwidth, Downstream Bandwidth, Mode |
| Session Limit | Name, Status, Source Type |
| Gateway QoS Service | Service Name, Protocol, Source Port Range, Destination Port Range, Description |
| Gateway QoS global | WAN Interface, Status, UDP Bandwidth Control, Limited Bandwidth Ratio, Outbound TCP ACK Prioritize, Direction, Inbound/Outbound Bandwidth, Class1/Class2/Class3/Others |
| Class Rule | Status, IP Version, Local Address, Remote Address, DSCP, Service Name, QoS Class |
| VoIP Prioritization | Enable the First Priority for VoIP SIP/RTP, SIP UDP Port |
| Switch QoS / DSCP Mapping | Rule Name, IP Version, Queue, Type |
| Switch QoS / Queue Scheduling | Rule Name, IP Version, Queue, Type, Remark DSCP Value |
| OUI Based VLAN | OUI Profile, VLAN ID, Priority |

### 5.9 Network profiles (`Network Config > Profiles`)

| Profile type | Capability / parameters |
| --- | --- |
| Groups | IP group, IPv6 group, IP-Port group, IPv6-Port group, MAC group, Location group, Domain group, OUI profile group |
| Time Range | time windows for schedules and policy actions |
| Rate Limit Profile | Name, Download Limit, Upload Limit |
| PPSK Profile | PPSK Expiration, PPSK Rate Limit Profile, entry Name, Passphrase, MAC Address, batch Number of PPSK, PPSK Name Prefix, Passphrase Length, VLAN Assignment, VLAN Interval |
| RADIUS Profile | Authentication Type, VLAN ID, Session-Timeout, Rate Limit, Traffic Limit, VLAN Assignment, Require Message-Authenticator, Authentication Server IP/URL, RadSec, Authentication Port, Authentication Password, RADIUS Accounting, Interim Update, Interim Update Interval, Accounting Server IP, Accounting Port, Accounting Password, Radius Proxy, RADIUS CoA, CoA Password |
| LDAP Profile (common) | Status, Name, Bind Type, Server Address, Destination Port, Use SSL, Regular DN, Regular Password, Common Name Identifier, Base Distinguished Name, Additional Filter, Group Distinguished Name |
| LDAP Profile (Google) | Status, Name, Bind Type, Server Address, Destination Port, Common Name Identifier, Base Distinguished Name, Google Certificate |
| APN Profile | Profile Name, PDP Type, APN Type, APN, Username, Password, Authentication Type, Apply to SIM |

### 5.10 Network security (`Network Config > Security`)

| Subsection | Capability / parameters |
| --- | --- |
| Gateway ACL | Description, Status, Direction, Policy, Protocols, Network / SSID / IP Group / IP-Port Group / IPv6 Group / IPv6-Port Group selection, Location, Location Group, Gateway Management Page, Domain Group, Time Range, Bi-Directional, States Type |
| Switch ACL | Description, Status, Policy, Protocols, Time Range, Ethertype, Bi-Directional, source/destination group selectors for IP, IP-Port, MAC, IPv6 |
| EAP ACL | Description, Status, Policy, Protocols, source/destination group selectors, SSID binding |
| URL Filtering (gateway) | Block Page, Block Page Message, Safe Search, Name, Status, Policy, Source Type, Time Schedule, Mode, Content Filtering |
| URL Filtering (AP) | Name, Status, Policy, Source Type, URL Path |
| Application Control | Rules Name, Schedule, Policy, QoS Class, Select Apps, Description, Select Rules |
| IDS/IPS | Type, GEO Enforcer, Security Level, Effective Time |
| Threat management in site | Block, Isolate Device, Signature Suppression, Allow, Direction, Track By, IP Address/Network/Subnet |
| Threat management globally | Threat Management List, Threat Management Map, Block, Isolate Device, Signature Suppression, Allow |
| Firewall state timeouts | ICMP, Other, TCP Close, TCP Close Wait, TCP Established, TCP FIN Wait, TCP Last ACK, TCP SYN Recv, TCP SYN Sent, TCP Time Wait, UDP Other, UDP Stream |
| Firewall options | Broadcast Ping, Receive Redirects, Send Redirects, SYN Cookies |
| Flood Defense | Multi-Connections TCP SYN Flood, Multi-Connections UDP Flood, Multi-Connections ICMP Flood, Stationary Source TCP SYN Flood, Stationary Source UDP Flood, Stationary Source ICMP Flood |
| Packet Anomaly Defense | Block TCP Scan with RST, Block Ping of Death, Block Large Ping, Block Ping from WAN, Block ICMP Timestamp Request Remote Date Disclosure, Block WinNuke Attack, Block TCP Packets with SYN and FIN Bits Set, Block TCP Packets with FIN Bit but No ACK Bit Set, Block Packets with Specified Options |
| DAI | Dynamic ARP Inspection controls |
| DHCP Snooping | DHCP Snooping controls |

### 5.11 Device config (`Device Config`)

#### 5.11.1 Gateway

| Subsection | Capability / parameters |
| --- | --- |
| Dynamic DNS | Service Provider, Status, Interface, Username, Password, Domain Name, Interval Mode, Update Interval, Update URL |
| DNS Proxy | Proxy Type, DNS Server, Bogus DNS Reply, Primary DNS Server, Secondary DNS Server, Apply Network |
| DNS Cache | DNS caching controls |
| MAC Filtering | Type, Direction, Name, Policy |
| IP-MAC Binding / ARP defense | ARP Spoofing Defense, Permit the packets matching the IP-MAC Binding entries only, Send GARP packets when ARP attack is detected, Interface, Interval, IP Address, MAC Address, Description, Export to DHCP Address Reservation, Status |
| UPnP | Interface, Networks |
| IPTV | IGMP Proxy, IGMP Version, IPTV enable, Mode, WAN Port, Port Mode |

#### 5.11.2 Switch

| Subsection | Capability / parameters |
| --- | --- |
| Port Profile | 802.1X Control, Port Isolation, Flow Control, EEE, Multicast Fast Leave, Loopback Control, LLDP-MED, Bandwidth Control, Ingress Rate Limit, Egress Rate Limit, Rate Mode, Broadcast Threshold, Multicast Threshold, Unknown Unicast Threshold, Action, Recover Time, DHCP L2 Relay, Format, 802.1p Priority, Trust Mode |
| Port Settings base | Name, Port Labels, Native Network, Network Tags Setting, Voice Network, Link Speed, Profile, Profile Overrides |
| Profile override | PoE Mode, 802.1X Control, Port Isolation, Flow Control, EEE, Multicast Fast Leave, Loopback Control, Bandwidth Control, Ingress/Egress Rate Limit, Rate Mode, Broadcast Threshold, Multicast Threshold, Unknown Unicast Threshold, Action, Recover Time, DHCP L2 Relay, 802.1p Priority, Trust Mode |
| Mirroring port | PoE Mode, Flow Control, EEE, Bandwidth Control, Ingress/Egress Rate Limit, 802.1p Priority, Trust Mode |
| LAG | LAG ID, Static LAG, Active LACP / Passive LACP |
| VRRP | VRRP Name, VRID, Device List, Virtual IP, Advertise Timer, Preempt Mode, Delay Time, Authentication |

#### 5.11.3 AP

| Subsection | Capability / parameters |
| --- | --- |
| EoGRE Tunnel | Tunnel MTU, Keep Interval, Max Keepalive Skip Count, Primary Gateway IP Address |
| Bluetooth Settings | Status, Console, Passcode, Transmit Power, Aging Time |
| IoT Transport Streams | Name, Status, Server Type, Server URL, Authentication, Access Token, Client ID, SSL/TLS, CA File, Client Certificate File, Format Type, Device Class, BLE Periodic Telemetry, Reporting Interval, Report Device Counts Only, BLE Data Forwarding, RSSI Reporting Format, Filters |
| Bluetooth Advertising | Name, Status, UUID Value In Advertising Packets, Major Value In Advertising Packets, Minor Value In Advertising Packets, RSSI Calibration Value, Advertising Interval, Device List |

### 5.12 Devices, clients, accounts, and operational states

#### 5.12.1 Device states and health

Device health buckets:

- `Good (8-10)`
- `Fair (4-7)`
- `Poor (1-3)`
- `No data`

Device connection states:

- `PRECONFIGURED`
- `PENDING`
- `ISOLATED`
- `CONNECTED`
- `MANAGED BY OTHERS`
- `HEARTBEAT MISSED`
- `DISCONNECTED`
- `ADOPTED FAILED`

Important operational behaviors:

- `Heartbeat Missed` is an intermediate state after missing inform packets for `30s`; after `5 min` it becomes `Disconnected`.
- pending devices can be batch-adopted with defaults or manual credentials.
- configuration-result page only shows abnormal results.

#### 5.12.2 Client states

Client connection states:

- `PENDING`
- `AUTHORIZED`
- `CONNECTED`
- `AUTHENTICATION-FREE`
- `DISCONNECTED BLOCKED`

Client configurable fields:

- Client Name
- Rate Limit
- Lock to Wireless Device
- Use Fixed IP Address

#### 5.12.3 Hotspot business objects

| Object | Main fields |
| --- | --- |
| Voucher Group | Vouchers Group Name, Portal Privilege, Code Length, Code Format, Amount, Portal Logout, Type, Voucher Validity, Duration Type, Timing, Duration, Rate Limit, Traffic Limit, Unit Price, Description |
| Voucher print pattern | Logo/Title, SSID & Network, Duration, Limit Counts, Print Comments, Position |
| Local User | Portal, Username, Password, Status, Portal Logout, Authentication Timeout, MAC Address Binding Type, Maximum Users, Name, Telephone, Rate Limit, Traffic Limit |
| Survey | Survey Name, Duration, custom questions, publish lifecycle |
| Hotspot Operator | Username, Password, Role (`Admin` / `Viewer`), Description, Site Privileges |

#### 5.12.4 Accounts and RBAC

Default/admin roles:

- Owner
- Super Admin
- Admin
- Viewer
- Custom roles
- MSP Owner / MSP Super Administrator / MSP Administrator / MSP Viewer

Account objects:

| Object | Main fields |
| --- | --- |
| Custom role | role name + permission matrix |
| Local user account | Valid Period, Username, Password, Role, Site Privileges, Email, Alert/Event Emails |
| Cloud user account | Valid Period, TP-Link ID, Role, Site Privileges, Alert/Event Emails |
| Account Manager invite | TP-Link ID, Select Organizations, Organization Specific, Role, Alert Emails |

### 5.13 Monitoring and maintenance (`Dashboard`, `Map`, `Insights`, `Logs`, `Tools`, `IntelliRecover`)

#### 5.13.1 Dashboard and report metrics that are mandatory to replicate

| Surface | Metrics / visual data |
| --- | --- |
| Site Overview | Site Health Score, 24h Site Health Trend, WAN speed test results, Internet Activity, client-count overlay, Top 5 Clients by Traffic, Top 5 Apps by Traffic, AP Density, Channel Utilization, Network Overview device counts/failures, ISP Activity / throughput |
| Topology | link relationships, traffic rates between nodes, root-node logic, device summaries, client groups, LAN/SSID filtering |
| Wi-Fi | onboarding time distribution, RSSI distribution, Top 5 AP, 24h Wi-Fi Experience |
| Clients | active client total, wired vs wireless split, Top 5 Clients by Uptime, client trend, distribution by band, distribution by SSID |
| Traffic | application/category/client traffic distribution, Tx/Rx views, allow/block app lists |
| Reports > Summary | Site Health Score radar (`Wi-Fi`, `Client`, `WAN`, `Device`), total device counts, client connection trends, Tx/Rx traffic ratio |
| Reports > Wired | Gateway Utilization (`CPU`, `Memory`), ISP Load (`Throughput`, `Latency`), Switch Health Trends, Switch Status, Average PoE Utilization |
| Reports > Wireless | wireless traffic by `2.4/5/6 GHz`, AP Health Trends, AP Status, Top 5 APs, Top 5 SSIDs |
| Reports > Client & Application | clients association activities, clients with onboarding time, application-category byte consumption |
| Application Analytics | application-layer traffic via DPI |
| Alerts/Events/Audit | severity, category, timestamps, recipients, exportability |
| VPN Status | client/server/tunnel stats per protocol, packets, bytes, uptime, users, addresses, cryptographic fields |
| Device health | health score, connection state, migration marker, mesh/no-wire marker |
| IntelliRecover | monitored endpoints, retry parameters, reboot events |

#### 5.13.2 Network tools

| Tool | Capability / parameters |
| --- | --- |
| Network Check | Device Type, Test, Sources, Destination Type, Advanced Test Settings |
| Packet Capture | Device Type, Sources, Interface Type, Capture Mode, Duration, Single Packet Size |
| Terminal | CLI / shell access surface |
| Cable Test | cable diagnostics |
| Interference Detection | scan and retention history |
| Remote Access | Tunnel Name, Status, Protocol, Internal Host, Port, Valid Period |

### 5.14 Firmware, SD-WAN, MSP, and cluster

#### 5.14.1 Firmware lifecycle

| Area | Capability / parameters |
| --- | --- |
| Upgrade Settings | Join Early Access Program, Channel (`Stable`, `Beta`, `Release Candidate`), Device Update Notifications, Device Update Email Notifications |
| One-Time Upgrade | select device model(s), select channel, view release note, select sites, set upgrade time |
| Periodic Upgrade | schedule, target sites, target models, target channel, recurring window |
| Upload Firmware | upload file, match model, Application Sites |
| Rollback | rollback only for firmware upgraded within `14 days`, schedule rollback time |

#### 5.14.2 SD-WAN

SD-WAN shape:

- hub-spoke model
- optional spoke-spoke direct channels
- NAT-based subnet conflict resolution
- WAN selection per gateway
- network-segment assignment and conflict detection
- topology/list/map visualization switch

SD-WAN creation parameters:

- Group Name
- Description
- Subnet Conflicts Solution
- Hub Device
- Spoke Device
- WAN Port
- Network Segment

Prerequisite behaviors:

- at least one gateway with public IP
- WANs without DMZ
- non-overlapping segments unless subnet-conflict solution is used
- controller port forwarding on adopted public-IP gateway

#### 5.14.3 MSP mode

MSP view functional pillars:

- Customer Monitoring
- Customer Management
- Account Settings

Customer operations:

- Add New Customer
- Copy existing customer
- Import customer from another controller
- launch per-customer controller
- add sites and devices under selected customer

#### 5.14.4 Cluster modes

Cluster modes:

- `Hot-Standby Backup`
- `Distributed Cluster`

Hot-standby setup model:

- enable cluster
- choose mode
- set `Local IP/Hostname`
- set `Remote IP/Hostname`
- set `Initial Status` (`Primary` / `Secondary`)
- set shared `Key`
- reboot nodes

Distributed cluster setup model:

- at least `3` nodes
- static IP only
- Java 17 + MongoDB 7.0 + aligned time
- define node name and management hostname/IP
- define device management hostname/IP
- define device management port, discovery port, monitor port
- download generated init properties
- replace `/opt/tplink/EAPController/data/cluster/omada_distributed_internal_mongo_cluster.properties`
- initialize each node with `omadacluster`

## 6. Feature map for OpenWrtHub redesign

Suggested Omada-to-OpenWrtHub capability map:

| Omada capability family | OpenWrtHub redesign block |
| --- | --- |
| Global View | Fleet / organization command layer |
| Site View | Site / environment workspace |
| Dashboard + Insights | Observability layer |
| Network Config | Fabric and policy layer |
| Device Config | Device-role tuning layer |
| Devices + Clients | Inventory and endpoint operations |
| Hotspot + Accounts | Identity / access / guest flows |
| Logs + Alerts + Audit | Eventing and compliance layer |
| Firmware + IntelliRecover | Lifecycle and self-healing layer |
| Open API + Webhooks + SAML | Integration and automation layer |
| SD-WAN + MSP + Cluster | Multi-site / multi-tenant / HA layer |

## 7. Cyberpunk redesign consequences

What can change safely:

- visual language
- typography
- iconography
- surface density
- motion
- panel composition
- terminology overlays, as long as original intent remains discoverable

What cannot be lost:

- `Global View` vs `Site View` split
- drill-down from summary widgets to tables/details
- time filters (`1D`, `1W`, `1M`) and report export
- health scoring and historical trends
- list filtering, column customization, and pagination
- batch operations on devices and clients
- model/role/version-based gating
- template-based multi-site management
- all auth modes
- all VPN modes
- all logging / notification paths
- HA / MSP / SD-WAN workflows

High-value redesign cues for OpenWrtHub:

- keep Omada's operational completeness, but compress context-switching by making summary -> detail transitions feel like one continuous workspace
- make states brutally obvious: `Connected`, `Pending`, `Heartbeat Missed`, `Blocked`, `Resolved`, `Failed`, `Incompatible`
- treat health, traffic, and auth as first-class visual systems, not secondary tabs
- preserve "quick ops" everywhere; Omada uses them heavily for day-2 workflows
- preserve side windows / management drawers for multi-object comparison; this is operationally valuable

## 8. Bottom line

Omada is effectively a full network operating console with six big layers:

- controller plane
- site/fabric design
- device role configuration
- authentication and identity
- observability and incident handling
- lifecycle / resilience / multi-site orchestration

For OpenWrtHub cyberpunk redesign, safest strategy is not "copy screens" but "replicate capability graph". This document captures that graph in a form usable for IA design, UX flows, dashboard planning, config modeling, and parity tracking.
