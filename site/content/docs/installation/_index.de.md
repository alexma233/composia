---
title: "Installation"
date: '2026-05-26T00:00:00+08:00'
weight: 10
---

Composia hat drei Laufzeit-Binärdateien und -Images:

| Komponente | Zweck |
|-----------|---------|
| `composia-controller` | Führt die API, die Web-UI, die Aufgabenwarteschlange, das Sollzustand-Git-Repository und Controller-Integrationen aus. |
| `composia-agent` | Läuft auf jedem Docker-Node und führt Docker-Compose-Operationen aus. |
| `composia` | CLI für Terminals, Skripte und Automatisierung. |

## Bestehende Installationen aktualisieren

Aktualisiere den Controller, alle Agents und die CLI zusammen. Warte nach Möglichkeit, bis keine Aufgaben mehr laufen oder in der Warteschlange stehen.

## Wähle eine Methode

| Methode | Am besten für |
|--------|----------|
| [Docker Compose](docker-compose/) | Schnelle All-in-One-Bereitstellung mit Controller, lokalem Agent und Web-UI. |
| [Paketmanager und Binärdateien](package-managers/) | Nicht-Container-Installationen, Betriebssystempakete, Nix, AUR und manuelle Archive. |
| [Konfiguration](configuration/) | Konfigurationsdateien, Web-Zugriff, Age-Schlüssel-Einrichtung und vollständige globale Konfigurationsreferenz. |

[Migration von der separaten Web-UI](/docs/installation/migrate-web/)

Für Source-Builds siehe [Entwickler-Leitfaden: Source Build](/docs/developer-guide/source-build/).
