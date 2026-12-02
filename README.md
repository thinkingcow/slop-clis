# slop-clis
AI generated command line programs I find useful

I've coached AI bots to write these CLI programs for me.  I use them on Linux; they may or may not work for you.  I've instructed them to be
constructed using the "GO" language, using a minimum of external dependencies where possible.  That should make them easy to build and distribute as
single binaries.  Other than inspecting the code and making minor changes to Printf strings, they are 100% AI generated.

My primary purpose for making them available is to provide a context for future AI modification.  If you want to add or change features, feed the files to your
favorite coding assistant along with the requested modifications - I don't expect the code to be modified by hand.

## find-tracks
I use OSMAND to track all of my hikes; the GPX track files end up somewhere on my hard drive.  I have 100's of them,  Sometimes my hiking buddies ask: 

> "Remember that 11 mile hike we did at such and such a place a few years ago?  Can you send me the track?".

Since the track files are named by date, I'd have to search through lots of files to find the right one. *find-tracks* does that for me - I specify a hike location, and it identifies all of the hikes I've recorded near there, and summarizes the date and distance.

On addition, *find-tracks* will create a single "combined" GPX file with all of the matching tracks that I can upload to a Google "mymap" to easily explore (or share)
hikes.

To build *find-tracks*, download `find-tracks.go` into a clean directory, and with a recent version of GO, run:
```
go mod init find-tracks
go mody tidy
go build
```
