# NXRLS Relay

**SRTla-Bonding-Empfänger, SRT-Server und Weboberfläche in einem Programm.** Frei für alle (MIT-Lizenz).

Gebaut für IRL- und Außen-Livestreams: Moblin oder BELABOX schicken das Bild über mehrere Mobilfunkverbindungen gleichzeitig, NXRLS Relay setzt es wieder zusammen und gibt es als SRT an OBS, vMix & Co. weiter. Geräte wie Kiloview-Encoder senden direkt per SRT.

- **SRTla-Bonding** für Moblin, BELABOX, IRL Pro. Eigene Neuimplementierung, getestet mit dem Original-Sender von BELABOX.
- **Laufzeitausgleich:** Langsamere Leitungen (z. B. Mobilfunk neben WLAN) werden nicht mehr durch falsche Verlustmeldungen ausgebremst. Mehr dazu unten.
- **SRT senden und abspielen** mit getrennten Keys (`live_…` zum Senden, `play_…` zum Abspielen)
- **Weboberfläche** mit Login. Streams anlegen, Links mit einem Klick kopieren, Live-Werte (Bitrate, RTT, Verluste) und **Auslastung jeder einzelnen Bonding-Verbindung**
- **Sperre pro Stream:** Ein gesperrter Stream lässt sich nicht versehentlich löschen und bekommt keine neuen Keys
- **QR-Code für Moblin:** einscannen, und der Stream ist in Moblin fertig eingerichtet
- **Keys verdeckt**, bis du sie aufdeckst, damit sie bei einer Bildschirmfreigabe nicht im Stream landen
- **NOALBS-Statistik** für automatisches Szenenwechseln (Typ `SrtLiveServer`, auch `OpenIRL` wird verstanden)
- **Keine Domain nötig.** IP-Adresse und Ports reichen
- **Ein einziges Programm** ohne Abhängigkeiten, per Docker oder direkt startbar

---

## Schnellstart (Ubuntu / Debian)

Auf einem leeren Server (Ubuntu 24.04 oder 26.04) genügt eine Zeile:

```bash
curl -fsSL https://raw.githubusercontent.com/Pirato-ttv/NXRLS-Relay/main/install.sh | sudo bash
```

Der Installer richtet Git und Docker ein, falls sie fehlen, lädt NXRLS Relay nach `/opt/nxrls-relay`, startet es und zeigt dir die Adresse der Weboberfläche sowie das Passwort an. Ist die Firewall `ufw` aktiv, gibt er die nötigen Ports frei. Rufst du ihn noch einmal auf, aktualisiert er die vorhandene Installation. Streams, Keys und Passwort bleiben erhalten.

Danach geht alles von überall mit `sudo nxrls-relay`, zum Beispiel `sudo nxrls-relay update`.

**Von Hand:**

```bash
git clone https://github.com/Pirato-ttv/NXRLS-Relay.git
cd NXRLS-Relay
./relay.sh install
```

Weitere Befehle (mit dem Auto-Installer `sudo nxrls-relay` statt `./relay.sh`):

| Befehl | Wirkung |
|---|---|
| `./relay.sh update` | neueste Version holen und neu starten |
| `./relay.sh password` | Admin-Passwort anzeigen |
| `./relay.sh logs` | Live-Log |
| `./relay.sh status` | Status, Adresse, Ports |
| `./relay.sh restart` / `stop` | neu starten / stoppen |

Einstellungen stehen in `.env` (Vorlage: `.env.example`). Danach `./relay.sh restart`.

### Ports

| Port | Protokoll | Wofür |
|---|---|---|
| 5000 | UDP | SRTla, Moblin, BELABOX |
| 4001 | UDP | SRT senden, Kiloview, OBS, Larix |
| 4000 | UDP | SRT abspielen, OBS, vMix |
| 3000 | TCP | Weboberfläche |
| 8080 | TCP | NOALBS-Statistik |

Diese Ports müssen in der Firewall bzw. beim Hoster freigegeben sein. Die Port-Nummern sind dieselben wie beim OpenIRL SRTla Receiver. Wer umsteigt, muss in den Geräten also nur die Keys tauschen.

---

## Geräte einrichten

Lege in der Weboberfläche einen Stream an und öffne **Links & Keys**. Dort steht für jeden Fall der fertige Link zum Kopieren.

**Moblin, am einfachsten per QR-Code:** In der Weboberfläche bei **SRTla** auf **QR** klicken und den Code mit der iPhone-Kamera scannen. Moblin legt den Stream dann fertig an, mit Name, Link und Latenz. Scannt man erneut, etwa nach „Neue Keys“, wird der gleichnamige Stream in Moblin aktualisiert. Der Code wird auf deinem Server erzeugt, die Keys gehen an keinen fremden Dienst. Achtung: Der Code enthält die Adresse, mit der du die Oberfläche geöffnet hast. Öffne sie deshalb über die öffentliche IP bzw. Domain oder setze `RELAY_PUBLIC_HOST`.

**Moblin, von Hand:** Unter Stream → URL den **SRTla**-Link eintragen, z. B.
`srtla://203.0.113.10:5000?streamid=live_…`
Danach Bonding in Moblin einschalten. Als Latenz sind 2000 ms oder mehr empfehlenswert.

**BELABOX:** Als Empfänger einen eigenen Server eintragen: Adresse = Server-IP, Port = `5000`, Stream-ID = dein `live_…`-Key.

**Kiloview und andere SRT-Encoder:** SRT im Modus *Caller*, Adresse = Server-IP, Port = `4001`, Stream-ID = dein `live_…`-Key. Bei Geräten mit einem einzigen URL-Feld den Link **SRT senden** verwenden.

**OBS:** Quelle *Medienquelle* hinzufügen, *Lokale Datei* abwählen, bei *Eingabe* den Link **SRT abspielen** eintragen (`srt://…:4000?streamid=play_…`), Eingabeformat `mpegts`.

**NOALBS:** In der Weboberfläche bei **NOALBS-Eintrag** auf Kopieren klicken und den Block in die Liste `streamServers` der NOALBS-`config.json` einfügen:

```json
{
  "streamServer": {
    "type": "SrtLiveServer",
    "statsUrl": "http://203.0.113.10:8080/stats/play_…",
    "publisher": "live"
  },
  "name": "NXRLS",
  "priority": 0,
  "enabled": true
}
```

Der Typ `SrtLiveServer` funktioniert mit jeder NOALBS-Version. Dieselbe Adresse liefert auch das Format für den Typ `OpenIRL`, bestehende Einträge laufen also unverändert weiter. Bei Bonding-Streams ist `pktRcvDrop` die Zahl der Pakete, die nie angekommen sind.

---

## Einstellungen

Alle Einstellungen sind Umgebungsvariablen. Bei Docker stehen sie in `.env`.

| Variable | Standard | Bedeutung |
|---|---|---|
| `RELAY_ADMIN_PASSWORD` | *(wird erzeugt)* | Passwort der Weboberfläche |
| `RELAY_PUBLIC_HOST` | *(Adresse im Browser)* | IP oder Domain, die in den Links angezeigt wird |
| `RELAY_HTTP_PORT` | 3000 | Weboberfläche |
| `RELAY_STATS_PORT` | 8080 | NOALBS-Statistik |
| `RELAY_SRTLA_PORT` | 5000 | SRTla |
| `RELAY_SRT_PUBLISH_PORT` | 4001 | SRT senden |
| `RELAY_SRT_PLAY_PORT` | 4000 | SRT abspielen |
| `RELAY_LATENCY_MS` | 0 (= 120 ms) | Mindest-Latenz des Servers. Es gilt der höhere Wert von Sender und Server |
| `RELAY_SRTLA_NAK_HOLD_MS` | auto | Laufzeitausgleich: `auto` misst ihn selbst, eine Zahl legt ihn fest, `0` schaltet ihn ab |
| `RELAY_DATA_DIR` | `./data` (Docker: `/data`) | Speicherort für Streams und Passwort |
| `RELAY_LOG_LEVEL` | info | `debug`, `info`, `warn`, `error` |

### Ohne Docker

```bash
go build -o nxrls-relay ./cmd/nxrls-relay
RELAY_ADMIN_PASSWORD=geheim ./nxrls-relay
```

Fertige Programme für Linux (x86 und ARM, z. B. Raspberry Pi) gibt es bei jedem Release.

---

## Wie es funktioniert

```
Moblin / BELABOX ──SIM 1──┐
                 ──SIM 2──┼──► SRTla :5000 ──► SRT-Server ──► :4000 ──► OBS / vMix
                 ──SIM 3──┘                        ▲
Kiloview ─────────── SRT :4001 ────────────────────┘          :8080 ──► NOALBS
```

Der Sender verteilt die Pakete eines SRT-Streams auf mehrere Verbindungen. NXRLS Relay sammelt sie ein, gibt sie als einen Stream an den eingebauten SRT-Server weiter und schickt Bestätigungen über alle Verbindungen zurück. So erkennt der Sender, welche Leitung gerade gut läuft, und verteilt die Last selbst neu. Fällt eine Leitung aus, läuft der Stream über die übrigen weiter. Kommt sie zurück, wird sie automatisch wieder eingebunden.

### Laufzeitausgleich

Die Leitungen eines Senders sind unterschiedlich schnell: Mobilfunk ist oft 30–150 ms langsamer als WLAN. Pakete über die langsame Leitung kommen deshalb nach Paketen mit höherer Nummer an. Ein normaler SRT-Server meldet sie in dem Moment sofort als „verloren“. Moblin und BELABOX werten jede solche Meldung gegen die Leitung, über die das Paket lief. Die langsame Leitung bekommt dadurch immer weniger Daten, bis sie fast nichts mehr trägt (z. B. 99 % WLAN / 1 % Mobilfunk), und der Sender schickt ständig Pakete doppelt.

NXRLS Relay misst laufend, wie weit die Leitungen auseinanderliegen. So lange hält es Verlustmeldungen zurück und streicht alle Pakete heraus, die in der Zwischenzeit doch angekommen sind. Beim Sender kommen nur echte Verluste an.

Im Test mit WLAN und einer 80 ms langsameren Mobilfunk-Leitung mit 2 % Paketverlust:

| | ohne Ausgleich | mit Ausgleich |
|---|---|---|
| Verteilung WLAN / Mobilfunk | 94 % / 6 % | 77 % / 23 % |
| doppelt empfangene Pakete (30 s) | 849 | 83 |
| fehlende Pakete | 0 | 0 |

Die Oberfläche zeigt pro Leitung an, wie viel später sie ankommt, und oben den aktuellen Ausgleich. **Fehlend** zählt nur Pakete, die nie angekommen sind, auch nicht als Wiederholung. Nur diese verursachen Bildfehler.

**Tipp zur Latenz:** Wenn eine Leitung schlagartig ausfällt, braucht der Sender einen Moment, um verlorene Pakete über die anderen Leitungen neu zu schicken. Eine Latenz von 2000 ms oder mehr im Sender überbrückt das meist ohne sichtbaren Aussetzer.

## Entwicklung

```bash
go test -race ./...
```

Aufbau:

- `internal/srtla`: SRTla-Empfänger
- `internal/relay`: SRT-Server (Senden/Abspielen, Statistik)
- `internal/store`: Streams und Keys (`streams.json`)
- `internal/web`: Weboberfläche, API, NOALBS-Statistik
- `cmd/nxrls-relay`: Programmstart

## Lizenz

MIT. Du darfst NXRLS Relay frei nutzen, verändern, weitergeben und auch kommerziell einsetzen. Siehe [LICENSE](LICENSE) und [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
