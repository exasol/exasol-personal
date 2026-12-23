# Privacy and licensing

## Version checks

The Exasol Launcher periodically checks for newer launcher and database versions. The
request includes limited information such as the installed version, operating system, and
architecture. See the [Exasol Privacy Policy](https://www.exasol.com/privacy-policy/) for details.

The request also includes a deployment identity with a machine ID, a random identifier that the
launcher creates once and shares between all your deployments, so that Exasol can count
installations rather than deployments. It is not derived from your hardware, and the launcher
creates it only when the launcher version check is enabled.

Both checks are optional. Disable them during installation when required:

```bash
exasol install <preset> --no-launcher-version-check
exasol install <preset> --no-db-version-check
```

The database-version option applies to cloud deployments.

## Launcher license

The Exasol Launcher source code is available under the
[MIT License](https://github.com/exasol/exasol-personal/blob/main/LICENSE). You may use, modify, and
distribute it under those terms.

## Database license

Exasol Database is proprietary software provided by Exasol AG and is free for personal use. By
deploying it with the Exasol Launcher, you accept the
[Exasol Personal End User License Agreement](https://www.exasol.com/terms-and-conditions/#h-exasol-personal-end-user-license-agreement).

## More resources

- [Exasol Database documentation](https://docs.exasol.com/db/latest/home.htm)
- [Connect to Exasol](https://docs.exasol.com/db/latest/connect_exasol.htm)
- [Load data](https://docs.exasol.com/db/latest/loading_data.htm)
- [SQL reference](https://docs.exasol.com/db/latest/sql_reference.htm)
- [Exasol Community](https://community.exasol.com)
