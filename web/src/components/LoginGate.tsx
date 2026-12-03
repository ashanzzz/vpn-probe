import React, { useEffect, useState } from 'react';
import { Shield, Key, ArrowRight, AlertCircle, Loader2, Lock } from 'lucide-react';
import { api, getVersion, setStoredToken } from '../api/client';

interface LoginGateProps {
  onSuccess: (token: string) => void;
}

export const LoginGate: React.FC<LoginGateProps> = ({ onSuccess }) => {
  const [token, setToken] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [buildVersion, setBuildVersion] = useState('');

  useEffect(() => {
    let alive = true;
    getVersion()
      .then((v) => {
        if (alive && v?.version) setBuildVersion(v.version);
      })
      .catch(() => {
        // Ignore version lookup error before login
      });
    return () => {
      alive = false;
    };
  }, []);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanToken = token.trim();
    if (!cleanToken) {
      setError('请输入鉴权 Token');
      return;
    }

    setLoading(true);
    setError(null);

    try {
      const ok = await api.verifyAuth(cleanToken);
      if (ok) {
        setStoredToken(cleanToken);
        onSuccess(cleanToken);
      } else {
        setError('Token 验证失败：权限不足或密钥错误');
      }
    } catch (err: any) {
      setError(`验证错误: ${err.message || '网络连接失败'}`);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="min-h-screen bg-[#f8fafc] flex flex-col justify-center items-center px-4 sm:px-6 lg:px-8">
      <div className="sm:mx-auto sm:w-full sm:max-w-md">
        <div className="flex justify-center mb-3">
          <div className="w-12 h-12 bg-[#0f172a] rounded-md border border-slate-800 flex items-center justify-center text-white">
            <Shield className="w-6 h-6" />
          </div>
        </div>
        <h2 className="text-center text-[18px] font-bold tracking-tight text-[#0f172a]">
          vpn-probe 管理控制台
        </h2>
      </div>

      <div className="mt-5 sm:mx-auto sm:w-full sm:max-w-md">
        <div className="ashan-card py-6 px-6 sm:px-8 shadow-xs">
          <form className="space-y-4" onSubmit={handleSubmit}>
            <div>
              <label htmlFor="token" className="block text-[12.5px] font-semibold text-slate-800">
                鉴权 Token <span className="text-red-600">*</span>
              </label>
              <div className="mt-1.5 relative">
                <div className="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none text-slate-400">
                  <Key className="w-4 h-4" />
                </div>
                <input
                  id="token"
                  name="token"
                  type="password"
                  autoComplete="current-password"
                  required
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                  placeholder="请输入 auth_token / admin_token"
                  className="ashan-input h-9 pl-9 pr-3 text-[13px] font-mono"
                />
              </div>
              <p className="mt-2 text-[11px] text-slate-500 flex items-center gap-1.5">
                <Lock className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                <span>验证通过后将在本地会话保留凭证并按权限解锁控制台能力。</span>
              </p>
            </div>

            {error && (
              <div className="rounded-md bg-red-50 p-2.5 flex items-start space-x-2 border border-red-200 text-xs text-red-700">
                <AlertCircle className="w-4 h-4 flex-shrink-0 text-red-600 mt-0.5" />
                <span>{error}</span>
              </div>
            )}

            <div>
              <button
                type="submit"
                disabled={loading}
                className="ashan-btn ashan-btn-primary w-full h-9"
              >
                {loading ? (
                  <>
                    <Loader2 className="w-4 h-4 animate-spin" />
                    <span>验证凭证中...</span>
                  </>
                ) : (
                  <>
                    <span>进入工作台</span>
                    <ArrowRight className="w-4 h-4" />
                  </>
                )}
              </button>
            </div>
          </form>
        </div>

        <div className="mt-4 text-center text-[11px] font-mono text-slate-500">
          {buildVersion ? `vpn-probe · ${buildVersion}` : 'vpn-probe'}
        </div>
      </div>
    </div>
  );
};
