# NXRLS Relay 1.0.1

SRTla-Bonding-Empfänger, SRT-Server und Weboberfläche in einem Programm. Frei für alle (MIT).

## Neu in 1.0.1

- **Auto-Installer:** Auf einem leeren Server mit Ubuntu 24.04 oder 26.04 genügt eine Zeile. Git und Docker werden bei Bedarf mit eingerichtet
- **Kurzbefehl `nxrls-relay`:** Nach dem Auto-Installer geht alles aus jedem Ordner, z. B. `sudo nxrls-relay update`
- **Keys anzeigen** gibt es jetzt pro Stream unter „Links & Keys“ statt einmal für alle. Nach dem Update sind zunächst alle Keys verdeckt

Update auf dem Server: `sudo nxrls-relay update` oder im Projektordner `./relay.sh update`. Streams und Keys bleiben erhalten.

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
curl -fsSL https://raw.githubusercontent.com/Pirato-ttv/NXRLS-Relay/main/install.sh | sudo bash
```

Alternativ das Docker-Image `ghcr.io/pirato-ttv/nxrls-relay:v1.0.1` oder eines der fertigen Programme unten (Linux x86, ARM64, ARM, z. B. Raspberry Pi).

## Getestet

Im Einsatz getestet mit Moblin über WLAN und Mobilfunk, im Labor mit dem BELABOX-Sender, Leitungsausfällen und Paketverlust. Rückmeldungen und Fehler bitte als Issue.
