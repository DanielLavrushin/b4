---
sidebar_position: 50
title: Integrations
description: The IPinfo token, dynamic DNS, the AI assistant, the MCP server and the Community Hub connection.
---

The **Integrations** tab connects b4 to outside services. **AI Assistant** lets b4 ask an AI provider about its settings, while **MCP server** lets an AI application ask b4. Changes are saved with **Save Changes** in the page header.

## IPinfo {#ipinfo}

| Field | What it does | Default |
| --- | --- | --- |
| **Access token** | The token for ipinfo.io. With it, the **Add to a set** dialog of the [Traffic](../connections.md#adding-addresses-and-networks-to-sets) page and the dashboard offers **Enrich with IPInfo**, which shows the organization, host name and location of an address. b4 requests these details from the router. **Get a token** opens ipinfo.io, where the free tier is enough. | Empty |

## Dynamic DNS {#dynamic-dns}

The card points a DNS name at the router's public IPv4 address and updates the name when the provider changes the address. [Opening the interface by name](./security.md#by-name) shows the setup.

| Field | What it does | Default |
| --- | --- | --- |
| **Enable dynamic DNS** | The switch in the card header. | Off |
| **Service** | The service that holds the name. DuckDNS is the only one. | **DuckDNS** |
| **Subdomain** | The part of the name before `.duckdns.org`. | Empty |
| **Token** | The token of the DuckDNS account, shown on its account page. | Empty |
| **HTTPS certificate** | Gets a Let's Encrypt certificate for the name and renews it. Turning it on accepts the Let's Encrypt terms. The certificate and the name in it are public, and scanners can find the router by them. | Off |

Under the fields, the card shows the name as a link to the web interface, the address it points to and the date the certificate expires. A failed update or certificate request shows its error there.

DuckDNS records the address the router's own requests come from. While they go out through a VPN, the name points to the VPN server.

The certificate needs no restart. With it, `https://` with the name opens without a browser warning, and `https://` with an IP address still shows one. Plain HTTP keeps working on the local network, while a page opened from the internet by the name over HTTP moves to HTTPS. A certificate set under **Settings > System > Web Server** stays in use for every other name, and the port then answers HTTPS only.

## AI Assistant {#ai-assistant}

The assistant explains settings inside the web interface. b4 sends the question to the chosen AI provider. While the assistant is on, the help of many fields, most of them in the set editor, has an **Ask AI** button. The info icon next to a field opens its help.

| Field | What it does | Default |
| --- | --- | --- |
| **Enable AI assistance** | The switch in the card header. | Off |
| **OpenAI**, **Anthropic**, **Ollama**, **OpenAI-compatible** | The provider. With OpenAI or Anthropic, the questions and the parts of the configuration they touch leave the router for that provider. With Ollama they stay local while **Endpoint** points to the router or a computer in the local network. | None |
| **Model** | The model, picked from the provider's list or typed in. | Empty |
| **API key** | Required for OpenAI and Anthropic, optional for OpenAI-compatible. **Set key** stores it on the router in a separate file outside the configuration. | Empty |

The **Advanced** section holds the connection details.

| Field | What it does | Default |
| --- | --- | --- |
| **Endpoint** | The address of the provider's API, filled in for each provider. Another value points to another server, such as a self-hosted one. With a saved **API key**, the model list of another server loads only after the settings are saved. | Per provider |
| **Route through a set** | The [proxy set](../sets/routing.md#upstream-socks5-proxy) that carries the assistant's requests to the provider. The set needs no targets. Without a set, or while the chosen one is disabled, the requests go out like the router's other connections. An **Endpoint** on the router or in the local network is reached directly. | **No set** |
| **Max tokens** | The longest answer, in tokens. | `4096` |
| **Temperature** | From 0 to 2. Lower values give more predictable answers. | `0.2` |
| **Timeout (s)** | How long one request may take. | `120` |

While the provider cannot be used, for example without a key, the card shows the reason.

## MCP server {#mcp-server}

The MCP server lets an AI application, such as Claude Desktop, Cursor or LM Studio, read the state of b4 and, when allowed, change its settings. The model runs in that application, so b4 needs no API key for it. [Connecting an AI assistant](./mcp.md) shows the setup.

| Field | What it does | Default |
| --- | --- | --- |
| **Enable MCP server** | The switch in the card header. The server uses the port of the web interface. | Off |
| **Access token** | The token the AI application presents. **Generate** creates one, **Regenerate** replaces it. Without a token, the application needs a [web login](./security.md#authentication) while one is set, and that login ends after a day without use or when the username or password changes. Without either, anyone who reaches the port can use the server, including changes and probes when they are allowed. | Empty |
| **Allow configuration changes** | Lets the AI change the sets and the MTProto, SOCKS5 and logging settings. Credentials and all other settings stay read-only. | Off |
| **Allow active probes** | Lets the AI make b4 fetch a domain and run Discovery, which sends real traffic from the router. | Off |
| **Client configuration** | The entry to paste into the AI application, with the address and the token. | - |

## Community Hub {#community-hub}

The connection to the Community Hub, where b4 users publish sets and report whether they work. [Community Hub](../community/index.md#switching-it-on) describes the card in full.

| Field | What it does | Default |
| --- | --- | --- |
| **Enable Community Hub** | Adds the **Community** page, the hourly sync and **Share** on the set cards and group headers of the **Sets** page. | Off |
| **Hub mirrors** | Addresses of the same hub, one per line, tried in order. Empty means `https://hub.b4core.app`. | Empty |
| **Hub public key** | Only for a self-hosted hub with its own key. The key of `hub.b4core.app` is built in. | Empty |

**Hub status** shows the catalogue, the last sync with its error and the hub addresses, and **Sync now** syncs at once. **Author identity** shows the key that signs the sets and reports sent from this router. **Show recovery code** gives the code that moves this key to another router, where **Restore from code** takes it in.
