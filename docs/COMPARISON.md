# How MeDrop compares

From each project's own pages, checked in December 2026. "Not stated" means we found no mention, not that it cannot be done. Apps change; please report mistakes.

| | MeDrop | LocalSend | KDE Connect | PairDrop | croc | Blip |
| --- | --- | --- | --- | --- | --- | --- |
| Different networks | Yes, direct only | No | Over a VPN | Yes | Yes | Yes |
| Shared clipboard | Yes | No | Yes | No | No | No |
| Terminal and headless machines | Yes | Yes | Yes | Needs a browser | Yes | Not stated |
| Resumes a broken transfer | Yes | Not stated | Not stated | Not stated | Yes | Yes |
| iPhone and iPad | Browser | App | App | Browser | Browser | App |
| In app stores | No | Yes | Yes | Website | Package managers | Yes |
| No account | Yes | Yes | Yes | Yes | Yes | No |
| Open source | Yes | Yes | Yes | Yes | Yes | No |

- **Different networks.** MeDrop connects your devices directly and has no server to carry files. On a network that allows no direct path, files wait. PairDrop, croc and others can pass files through a server, which gets them there more often.
- **Shared clipboard.** LocalSend and others can send a piece of text; "Yes" here means it follows you without sending.
- MeDrop has not had an independent security audit, and its Mac and Windows apps are not signed by Apple or Microsoft.

## Sources

[LocalSend](https://github.com/localsend/localsend), [KDE Connect](https://kdeconnect.kde.org/), [PairDrop](https://github.com/schlagmichdoch/PairDrop), [croc](https://github.com/schollz/croc), [Blip](https://blip.net/).
