# NXRLS Relay 1.0.1 (Beta)

SRTla-Bonding-Empfänger, SRT-Server und Weboberfläche in einem Programm. Frei für alle (MIT).

## Neu in 1.0.1

- **Sperre pro Stream:** Gesperrte Streams lassen sich weder löschen noch mit neuen Keys versehen
- **NOALBS-Fix:** Mit dem Typ `SrtLiveServer` fehlten Pflichtfelder, dadurch hätte NOALBS den Stream für offline gehalten. Beide Typen (`SrtLiveServer` und `OpenIRL`) nutzen jetzt dieselbe Adresse, den fertigen Eintrag gibt es in der Oberfläche zum Kopieren
- **Laufzeit pro Leitung** wird gegen die gerade schnellste Leitung gerechnet, diese steht bei +0 ms
- **Neues Design** im Look von Nexoralis Media
- **Handy-Ansicht:** Beschriftungen in den Kacheln brechen nicht mehr um

Update auf dem Server: im Projektordner `./relay.sh update`. Streams und Keys bleiben erhalten.

## Funktionen

- **SRTla-Bonding** für Moblin, BELABOX und IRL Pro (eigene Neuimplementierung)
- **SRT senden und abspielen** mit getrennten Keys (`live_…` / `play_…`), z. B. für Kiloview und OBS
- **Laufzeitausgleich:** Langsamere Leitungen (Mobilfunk neben WLAN) werden nicht mehr durch falsche Verlustmeldungen ausgebremst. Im Test lag die Verteilung bei 77/23 statt 94/6, ohne fehlende Pakete
- **Weboberfläche** mit Login, Live-Werten und Auslastung jeder Bonding-Leitung inkl. Laufzeit
- **„Fehlend“-Anzeige** für echte Bildfehler statt aufgeblähter „Verworfen“-Zahlen
- **QR-Code für Moblin:** Stream per iPhone-Kamera importieren
- **NOALBS-Statistik** für den Typ `SrtLiveServer` (jede NOALBS-Version), `OpenIRL` wird ebenfalls verstanden; fertiger NOALBS-Eintrag zum Kopieren
- **Keys verdeckt** bei Bildschirmfreigabe
- **Sperre pro Stream** gegen versehentliches Löschen und neue Keys
- **Keine Domain nötig.** Ports wie beim OpenIRL SRTla Receiver (5000, 4001, 4000, 8080, 3000)

## Installation

```bash
git clone https://github.com/Pirato-ttv/NXRLS-Relay.git
cd NXRLS-Relay
./relay.sh install
```

Alternativ das Docker-Image `ghcr.io/pirato-ttv/nxrls-relay:v1.0.1-beta` oder eines der fertigen Programme unten (Linux x86, ARM64, ARM, z. B. Raspberry Pi).

## Beta-Hinweis

Im Einsatz getestet mit Moblin über WLAN und Mobilfunk, im Labor mit dem BELABOX-Sender, Leitungsausfällen und Paketverlust. Rückmeldungen und Fehler bitte als Issue.
