[![Contributors][contributors-shield]][contributors-url]
[![Forks][forks-shield]][forks-url]
[![Stargazers][stars-shield]][stars-url]
[![Issues][issues-shield]][issues-url]
[![GPL-3.0 License][license-shield]][license-url]

<!-- PROJECT LOGO -->
<br />
<p align="center">

  <h1 align="center" style="margin-bottom:0px">Podgrab</h1>
  <p align="center">Maintained fork of <a href="https://github.com/akhilrex/podgrab">akhilrex/podgrab</a></p>

  <p align="center">
    A self-hosted podcast manager to download episodes as soon as they become live
    <br />
    <a href="https://github.com/etorhub/podgrab"><strong>Explore the docs »</strong></a>
    <br />
    <br />
    <a href="https://github.com/etorhub/podgrab/issues">Report Bug</a>
    ·
    <a href="https://github.com/etorhub/podgrab/issues">Request Feature</a>
        ·
    <a href="Screenshots.md">Screenshots</a>
  </p>
</p>



<!-- TABLE OF CONTENTS -->

## Table of Contents

- [About the Project](#about-the-project)
  - [Motivation](#motivation)
  - [Built With](#built-with)
  - [Features](#features)
- [Installation](#installation)
- [Checks](#checks)
- [License](#license)
- [Roadmap](#roadmap)
- [Contact](#contact)



<!-- ABOUT THE PROJECT -->

## About The Project

Podgrab is a self-hosted podcast manager which automatically downloads the latest podcast episodes. It is a light-weight application built using Go.

This repository is a modified version of [akhilrex/podgrab](https://github.com/akhilrex/podgrab), maintained at [etorhub/podgrab](https://github.com/etorhub/podgrab). It is developed here on its own, and is not intended to be merged back upstream. The modification notice is in [NOTICE](NOTICE).

It works best if you already know which podcasts you want to monitor. There is also a podcast search powered by iTunes.

Images are published as `ghcr.io/etorhub/podgrab`. The `latest` tag tracks the default branch, and each build is also tagged with its commit SHA. This fork does not use the upstream date version (`2022.07.07`).

### Motivation

Akhil Gupta originally built Podgrab for himself. During the COVID pandemic he started running without his phone, and wanted podcast episodes on a smart watch with bluetooth earphones. Most podcast apps do not expose the mp3 files, so he built a small tool and then shared it.

![Product Name Screen Shot][product-screenshot]
[More Screenshots](Screenshots.md)

### Built With

- [Go](https://golang.org/)
- [Go-Gin](https://github.com/gin-gonic/gin)
- [GORM](https://github.com/go-gorm/gorm)
- [SQLite](https://www.sqlite.org/index.html)

### Features
- Download/Archive complete podcast
- Auto-download new episodes
- Tag/Label podcasts into groups
- Download on demand
- Podcast Discovery - Search and Add podcasts using iTunes API
- Full-fledged podcast player - Play downloaded files or stream from original source. Play single episodes, full podcasts and podcast groups(tags)
- Add using direct RSS feed URL / OMPL import / Search
- Basic Authentication
- Existing episode file detection - Prevent re-downloading files if already present
- Easy OPML import/export
- Customizable episode names
- Dark Mode
- Self Hosted / Open Source
- Docker support

## Installation

The easiest way to run Podgrab is to run it as a docker container.

### Using Docker

Simple setup without mounted volumes (for testing and evaluation)

```sh
  docker run -d -p 8080:8080 --name=podgrab ghcr.io/etorhub/podgrab:latest
```

Binding local volumes to the container

```sh
   docker run -d -p 8080:8080 --name=podgrab -v "/host/path/to/assets:/assets" -v "/host/path/to/config:/config"  ghcr.io/etorhub/podgrab:latest
```

### Using Docker-Compose

Modify the docker compose file provided [here](https://github.com/etorhub/podgrab/blob/master/docker-compose.yml) to update the volume and port binding and run the following command

```yaml
version: "2.1"
services:
  podgrab:
    image: ghcr.io/etorhub/podgrab:latest
    container_name: podgrab
    environment:
      - CHECK_FREQUENCY=240
     # - PASSWORD=password     ## Uncomment to enable basic authentication, username = podgrab
      # Optional user and group for new files. Set both, or leave both unset.
      # - PUID=1000
      # - PGID=1000
    volumes:
      - /path/to/config:/config
      - /path/to/data:/assets
    ports:
      - 8080:8080
    restart: unless-stopped
```

```sh
   docker-compose up -d
```
### Build from Source / Ubuntu Installation

The Docker image is the simplest way to run Podgrab. A native build is documented below for people who prefer not to use Docker.

[Build from source / Ubuntu Guide](docs/ubuntu-install.md)
### Environment Variables

| Name            | Description                                                             | Default |
| --------------- | ----------------------------------------------------------------------- | ------- |
| CHECK_FREQUENCY | How frequently to check for new episodes and missing files (in minutes) | 30      |
| PASSWORD        | Set to some non empty value to enable Basic Authentication, username `podgrab`|(empty)|
| PORT            | Change the internal port of the application. If you change this you might have to change your docker configuration as well | (empty) |
| PUID            | User id for new files and directories under the data and config paths. Applied when PGID is an integer too. | (empty) |
| PGID            | Group id for new files and directories under the data and config paths. Applied when PUID is an integer too. | (empty) |

### Setup

- Enable *websocket support* if running behind a reverse proxy. This is needed for the "Add to playlist" functionality.
- Go through the settings page once and change relevant settings before adding podcasts.

## Checks

Formatting and tests run locally through [lefthook](https://github.com/evilmartians/lefthook) and in GitHub Actions. Install the pinned tools once, then install the git hooks:

```sh
go install github.com/evilmartians/lefthook/v2@v2.2.4
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
lefthook install
```

`git commit` formats staged Go files. `git push` runs `make check` (format, vet, lint, test, and build), which is the same suite CI runs on pull requests and pushes.

## License

Distributed under the GPL-3.0 License. See `LICENSE` for more information.

This program is a modified version of Podgrab. The modifications are maintained at https://github.com/etorhub/podgrab (2026). The original project is https://github.com/akhilrex/podgrab, written by Akhil Gupta. See `NOTICE`.

## Roadmap

- [x] Basic Authentication
- [x] Append Date to filename
- [x] iTunes Search
- [x] Existing episodes detection (Will not redownload if files exist even with a fresh install)
- [x] Downloading/downloaded indicator
- [x] Played/Unplayed Flag
- [x] OPML import
- [x] OPML export
- [x] In built podcast player
- [ ] Set ID3 tags if not set 
- [ ] Filtering and Sorting options
- [ ] Native installer for Windows/Linux/MacOS





<!-- CONTACT -->

## Contact

Etor — [github.com/etorhub/podgrab](https://github.com/etorhub/podgrab)

Original project by Akhil Gupta: [github.com/akhilrex/podgrab](https://github.com/akhilrex/podgrab)

<!-- MARKDOWN LINKS & IMAGES -->
<!-- https://www.markdownguide.org/basic-syntax/#reference-style-links -->

[contributors-shield]: https://img.shields.io/github/contributors/etorhub/podgrab?style=flat-square
[contributors-url]: https://github.com/etorhub/podgrab/graphs/contributors
[forks-shield]: https://img.shields.io/github/forks/etorhub/podgrab?style=flat-square
[forks-url]: https://github.com/etorhub/podgrab/network/members
[stars-shield]: https://img.shields.io/github/stars/etorhub/podgrab?style=flat-square
[stars-url]: https://github.com/etorhub/podgrab/stargazers
[issues-shield]: https://img.shields.io/github/issues/etorhub/podgrab?style=flat-square
[issues-url]: https://github.com/etorhub/podgrab/issues
[license-shield]: https://img.shields.io/badge/license-GPL--3.0-blue?style=flat-square
[license-url]: https://github.com/etorhub/podgrab/blob/master/LICENSE
[product-screenshot]: images/screenshot.jpg
