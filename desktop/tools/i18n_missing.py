#!/usr/bin/env python3
"""Listet deutsche Texte der App, die in ProxkubeDesktop/Assets/en.json noch fehlen.

Aufruf (im Ordner desktop):  python tools/i18n_missing.py
Neue Einträge in en.json ergänzen: Schlüssel = deutscher Text (interpolierte Teile als {0}, {1} …), Wert = Englisch.
"""
import os
import re,glob,json,sys
root=os.path.join(os.path.dirname(os.path.abspath(__file__)),'..','ProxkubeDesktop')

def parse_string(s,i,interp,verbatim):
    # s[i] is opening quote; returns (parts, holes_count, end_index)
    i+=1; parts=['']; holes=0
    while i<len(s):
        c=s[i]
        if verbatim and c=='"' and s[i+1:i+2]=='"': parts[-1]+='"'; i+=2; continue
        if not verbatim and c=='\\':
            nxt=s[i+1]; parts[-1]+={'n':'\n','t':'\t','"':'"','\\':'\\'}.get(nxt,'\\'+nxt); i+=2; continue
        if c=='"': return parts,holes,i+1
        if interp and c=='{':
            if s[i+1:i+2]=='{': parts[-1]+='{'; i+=2; continue
            # skip hole with nesting
            depth=1; i+=1
            while depth:
                ch=s[i]
                if ch=='"' or (ch=='$' and s[i+1:i+2]=='"') or (ch=='@' and s[i+1:i+2]=='"'):
                    j=i; ip=False; vb=False
                    while s[j] in '$@':
                        ip|=s[j]=='$'; vb|=s[j]=='@'; j+=1
                    _,_,i=parse_string(s,j,ip,vb); continue
                if ch=="'":
                    i = s.index("'", i+2 if s[i+1]=='\\' else i+1)+1; continue
                if ch=='{': depth+=1
                elif ch=='}': depth-=1
                i+=1
            parts[-1]+='{%d}'%holes; holes+=1; continue
        if interp and c=='}' and s[i+1:i+2]=='}': parts[-1]+='}'; i+=2; continue
        parts[-1]+=c; i+=1
    raise ValueError('eof')

def strings(s):
    i=0; res=[]
    while i<len(s):
        c=s[i]
        if s.startswith('//',i): i=s.index('\n',i); continue
        if s.startswith('/*',i): i=s.index('*/',i)+2; continue
        if c=="'":
            j=i+1
            if s[j]=='\\': j+=1
            j=s.index("'",j+1) if s[j+1:j+2]!="'" else j+1
            i=j+1; continue
        if c in '$@"':
            j=i; ip=False; vb=False
            while j<len(s) and s[j] in '$@':
                ip|=s[j]=='$'; vb|=s[j]=='@'; j+=1
            if j<len(s) and s[j]=='"' and (j==i or c in '$@'):
                parts,h,i=parse_string(s,j,ip,vb); res.append(''.join(parts)); continue
        i+=1
    return res

GER=re.compile(r'[äöüßÄÖÜ„“]|\b(der|die|das|und|nicht|mit|für|ist|ein|eine|einen|wird|werden|den|dem|auf|im|zu|von|noch|oder|bei|nach|aus|alle|keine?|läuft|Seite|Fehler|Neu|Neue|Erst|Bitte|jetzt|schon|nur|Datei|Ordner|Speicher|Knopf|Ausgabe|Anzeigen|Schließen|Abbrechen|Speichern|Löschen|Entfernen|Installieren|Aktualisieren|Prüfen|Starten|Kopieren|Zurück|Weiter|Einstellungen|Wartung|Betrieb|Verlauf|Hinweis|Achtung|Benutzer|Passwort|Schlüssel|Freigabe|Ergebnis|wählen|anlegen|erzeugen|testen|Zertifikate?|Sicherung|frei|belegt|bereit|Größe|Tage?n?|Stunden?|Minuten?|Sekunden?|Uhr|heute|gestern|Monitore|Sonntag|Montag|Dienstag|Mittwoch|Donnerstag|Freitag|Samstag|Netzwerk|Sicherheit|Eigene|Haushalt|Medien|Speicher|Überwachung|Allgemein|Daten|Werkzeuge|Ja|Nein|Alle|Installiert|Nicht installiert|Suchen|Konfiguration|Diagnose|Architektur|Einrichtung)\b')
SKIP=re.compile(r'^(-|--|\{0\}$|\\|/|https?:|ms-|[a-z0-9_.\-]+$|[A-Z_0-9]+$|jsonpath|get |kubectl|svc/|deployment|\^|\(\?)')
keys={}
for f in sorted(glob.glob(root+'/**/*.cs',recursive=True)):
    if 'ConfigLabelsDe' in f: continue
    for t in strings(open(f,encoding='utf-8').read()):
        if len(t.strip())<2 or SKIP.match(t) or not GER.search(t): continue
        keys.setdefault(t,f.split('/')[-1])
en=json.load(open(os.path.join(root,'Assets','en.json'),encoding='utf-8'))
# zusammengesetzte Texte („…“ + „…“) stehen als Ganzes in en.json
norm=lambda t: re.sub(r'\{\d+\}','{}',t).strip()
whole='\n'.join(norm(k) for k in en)
missing=[(k,f) for k,f in keys.items() if k not in en and norm(k) not in whole]
for k,f in missing: print(f'{f}: {json.dumps(k, ensure_ascii=False)}')
print(f'{len(missing)} von {len(keys)} Texten ohne Übersetzung')
