# NXRLS Relay 1.0.0 (Beta)

Erste öffentliche Version: SRTla-Bonding-Empfänger, SRT-Server und Weboberfläche in einem Programm. Frei für alle (MIT).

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

Alternativ das Docker-Image `ghcr.io/pirato-ttv/nxrls-relay:v1.0.0-beta` oder eines der fertigen Programme unten (Linux x86, ARM64, ARM, z. B. Raspberry Pi).

## Beta-Hinweis

Im Einsatz getestet mit Moblin über WLAN und Mobilfunk, im Labor mit dem BELABOX-Sender, Leitungsausfällen und Paketverlust. Rückmeldungen und Fehler bitte als Issue.
