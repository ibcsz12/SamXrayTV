using System;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Threading;

// Exposes the TV's local SDB port (26101) on 0.0.0.0:26102 so the owner can
// connect with `sdb connect <tv-ip>:26102` from the LAN.
internal static class SamXrayProxy
{
    private const int ListenPort = 26102;
    private const int TargetPort = 26101;
    private const string LogPath = "/opt/usr/home/owner/share/samxraytv/proxy.log";

    private static string TargetHost = "127.0.0.1";

    private static void Log(string s)
    {
        try { File.AppendAllText(LogPath, DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss") + " " + s + "\n"); } catch { }
    }

    private static int Main(string[] args)
    {
        string fromEnv = Environment.GetEnvironmentVariable("SAMXRAYTV_TV_IP");
        if (args.Length > 0 && args[0].Trim().Length > 0)
        {
            TargetHost = args[0].Trim();
        }
        else if (!string.IsNullOrEmpty(fromEnv) && fromEnv.Trim().Length > 0)
        {
            TargetHost = fromEnv.Trim();
        }

        try
        {
            var listener = new TcpListener(IPAddress.Any, ListenPort);
            listener.Start();
            Log("listen :" + ListenPort + " -> " + TargetHost + ":" + TargetPort);
            while (true)
            {
                TcpClient client = listener.AcceptTcpClient();
                ThreadPool.QueueUserWorkItem(_ => Handle(client));
            }
        }
        catch (Exception e)
        {
            Log("fatal: " + e);
            return 1;
        }
    }

    private static void Handle(TcpClient client)
    {
        try
        {
            client.NoDelay = true;
            using (var upstream = new TcpClient())
            {
                upstream.NoDelay = true;
                upstream.Connect(TargetHost, TargetPort);
                using (NetworkStream a = client.GetStream(), b = upstream.GetStream())
                {
                    var t1 = new Thread(() => Pump(a, b));
                    var t2 = new Thread(() => Pump(b, a));
                    t1.IsBackground = true; t2.IsBackground = true;
                    t1.Start(); t2.Start();
                    t1.Join(); t2.Join();
                }
            }
        }
        catch (Exception e)
        {
            Log("conn: " + e.Message);
        }
        finally
        {
            try { client.Close(); } catch { }
        }
    }

    private static void Pump(Stream from, Stream to)
    {
        var buf = new byte[16384];
        try
        {
            int n;
            while ((n = from.Read(buf, 0, buf.Length)) > 0)
            {
                to.Write(buf, 0, n);
                to.Flush();
            }
        }
        catch { }
        try { to.Close(); } catch { }
        try { from.Close(); } catch { }
    }
}
