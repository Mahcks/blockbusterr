---
title: Steven Lu
description: Use the public Steven Lu popular movies feed as a discovery source, with no account or API key.
---

Steven Lu is a public, daily-updated list of movies that currently appear popular. It is the same feed Radarr reads with its **StevenLu** import list. Blockbusterr can use it as the source for **Popular** movie jobs, so you can run it through your rules, previews, delivery caps, and schedule instead of adding everything Radarr's import list returns.

It needs no account, API key, or setup, and is available from v2.1.0.

## Create a Steven Lu job

Start Blockbusterr with `BLOCKBUSTERR_DRY_RUN=true` before creating custom jobs or changing delivery; follow the [quickstart dry-run setup](/getting-started/quickstart/). Custom jobs are created enabled; keep dry run on while you review previews.

1. Open **Jobs → New job → Custom Job**.
2. Choose **Popular** as the type and **Steven Lu** as the source. The media type is limited to movies.
3. Assign a movie rule set and a delivery cap.
4. Select **Preview** and review which movies pass before allowing delivery to Radarr.

## What the feed contains

The feed lists a few dozen movies at most, often around 15, in the order it publishes them. Each entry has a title, TMDB and IMDb IDs, and genres. A content limit above the feed's size does not return more movies.

The feed has no release year, rating, or vote count. If a **TMDB API key** is saved in **Settings → Connections → TMDB**, Blockbusterr fills these in from TMDB before applying your rules. Without one:

- **Year rules** are skipped for these movies, because the year is unknown.
- **Minimum rating and minimum votes rules** reject them, because the rating and vote count are treated as zero.
- **Genre rules** work, because the feed includes genres.

## Troubleshooting

- **Steven Lu is missing from sources:** choose the **Popular** type and the **Movie** media type. It is not offered for shows or other job types.
- **Every movie is rejected for rating or votes:** add a TMDB API key, or remove rating and vote requirements from the job's rule set.
- **Connection error:** confirm that the Blockbusterr host can reach `popular-movies-data.stevenlu.com`.

See [Jobs](/concepts/jobs/) for scheduling and [Rules](/concepts/rules/) for interpreting filter results.
