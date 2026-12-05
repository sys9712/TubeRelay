"""Allow running via `python -m media_transfer`."""

from media_transfer.app import main

if __name__ == "__main__":
    raise SystemExit(main())
