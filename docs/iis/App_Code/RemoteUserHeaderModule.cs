using System;
using System.Web;

/// <summary>
/// Minimal IIS ASP.NET IHttpModule that copies the Windows-authenticated user identity
/// into the X-Remote-User request header AFTER Windows Auth completes (PostAuthenticateRequest),
/// before IIS ARR proxies the request to Redmine Knowledge Hub (127.0.0.1:8080).
///
/// Why this is needed:
///   IIS URL Rewrite inbound rules execute during BeginRequest (BEFORE Windows Authentication),
///   so &lt;set name="HTTP_X_REMOTE_USER" value="{LOGON_USER}" /&gt; is always empty.
///
/// Deployment (no Visual Studio required — IIS compiles App_Code automatically):
///   1. Ensure the IIS Application Pool uses .NET CLR v4.0 (Integrated Pipeline).
///   2. Copy this file to &lt;IIS Site Root&gt;\App_Code\RemoteUserHeaderModule.cs.
///   3. Use docs/iis-web.config.example as web.config.
/// </summary>
public sealed class RemoteUserHeaderModule : IHttpModule
{
    public void Init(HttpApplication context)
    {
        context.PostAuthenticateRequest += OnPostAuthenticateRequest;
    }

    private static void OnPostAuthenticateRequest(object sender, EventArgs e)
    {
        var app = sender as HttpApplication;
        var ctx = app != null ? app.Context : null;
        if (ctx == null || ctx.Request == null)
        {
            return;
        }

        // Always strip any client-supplied header first to prevent spoofing.
        ctx.Request.Headers.Remove("X-Remote-User");

        var user = ctx.User;
        if (user != null && user.Identity != null && user.Identity.IsAuthenticated)
        {
            var name = (user.Identity.Name ?? string.Empty).Trim();
            if (name.Length > 0)
            {
                ctx.Request.Headers["X-Remote-User"] = name;
            }
        }
    }

    public void Dispose() { }
}
