# Company sign-in (OpenID Connect)

People can sign in to the web app with their company account, through any OpenID Connect provider such as Microsoft Entra ID, Okta or Keycloak. The company checks who they are. The gateway's own list of people still decides who may use the app and with which role.

## Set it up

1. In the company's provider, register a web application. Its redirect address is the web app's address followed by `/api/company/callback`, for example `http://127.0.0.1:8222/api/company/callback`.
2. Save the client secret in a file that only you can read (`chmod 600`).
3. Add this to the gateway's configuration file:

   ```json
   "company_sign_in": {
     "name": "Example Telecom",
     "issuer": "https://login.example.com",
     "client_id": "device-access-manager",
     "client_secret_file": "company_secret"
   }
   ```

4. On the **People** page, give each person their company account: their identifier at the provider.
5. Restart the gateway, so that it reads the new settings.

The company account is compared with the `sub` part of the identity, which never changes for a person. Set `"claim"` in `company_sign_in` to use another part, such as `oid` for Entra ID. `email` also works, but only if the provider says that it has verified the address.

To allow only the company account, add the person without a first password.

## What it does not do yet

- SSH still uses each engineer's own key. Turning off a company account stops new web sign-ins, but not the key or access that was already approved. Turn the person off on the **People** page as well.
- Someone who is already signed in to the web app stays signed in for up to 8 hours, unless they are turned off here.
- Signing out here does not sign out of the company.
- Roles do not come from company groups.
- The web app has no HTTPS yet, so it only works on the same computer.
