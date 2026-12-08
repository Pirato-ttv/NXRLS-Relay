# Verwendete fremde Software

NXRLS Relay enthält im fertigen Programm folgende Bibliotheken. Alle stehen unter freien Lizenzen, die eine Weitergabe unter MIT erlauben.

| Bibliothek | Zweck | Lizenz |
|---|---|---|
| [datarhei/gosrt](https://github.com/datarhei/gosrt) | SRT-Protokoll | MIT, Copyright (c) 2020-2022 FOSS GmbH |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | Schlüsselableitung für SRT-Verschlüsselung | BSD-3-Clause, Copyright The Go Authors |
| [benburkert/openpgp](https://github.com/benburkert/openpgp) | AES Key Wrap | BSD-3-Clause |
| [Montserrat](https://github.com/JulietaUla/Montserrat) | Schrift der Oberfläche (`internal/web/ui/assets/montserrat.woff2`, auf lateinische Zeichen reduziert) | SIL Open Font License 1.1, siehe `montserrat-OFL.txt` |
| [skip2/go-qrcode](https://github.com/skip2/go-qrcode) | QR-Codes (Kopie in `internal/third_party/qrcode`) | MIT, Copyright (c) 2014 Tom Harwood |

Der SRTla-Empfänger wurde neu geschrieben. Er setzt das SRTLA-Protokoll um, das ursprünglich vom [BELABOX-Projekt](https://github.com/BELABOX/srtla) entworfen wurde. Code aus BELABOX oder OpenIRL ist darin nicht enthalten.

Das Nexoralis-Media-Logo (`internal/web/ui/assets/nexoralis-*.png`, `favicon.png`) ist Eigentum der Nexoralis Media UG (haftungsbeschränkt) und fällt nicht unter die MIT-Lizenz.
