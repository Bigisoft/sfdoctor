# Add-on doctor

A small Sailfish OS app that checks the home-made add-ons on a Jolla phone: does every one of them work
right now, what is wrong if not, and can it be put right with one tap?

**Not released yet.** The design is in `docs/superpowers/specs`, the approved screens are in `docs/mockups`.

## Tests

`tools/test.sh` checks the format, vets and tests the helper in a container (Docker, on Windows through
WSL). `tools/test.sh race` runs the tests with the race detector and `tools/test.sh package` builds the
packages and installs them in a throwaway container.
