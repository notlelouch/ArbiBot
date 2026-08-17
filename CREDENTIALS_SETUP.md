# ArbiBot - API Credentials Setup Guide

## How to Add Your API Credentials for Real Data

The ArbiBot now supports real data from multiple cryptocurrency exchanges. To enable real data monitoring, you need to add your API credentials as environment variables.

### Step 1: Get API Credentials

#### KuCoin API
1. Go to https://www.kucoin.com/account/api
2. Create a new API key
3. Enable appropriate permissions (at minimum: "General" and "Spot Trading" read permissions)
4. Copy your:
   - API Key
   - API Secret
   - Passphrase

#### Bybit API
1. Go to https://www.bybit.com/app/user/api-management
2. Create a new API key
3. Enable "Spot Trading" permissions
4. Copy your:
   - API Key
   - API Secret

#### Hyperliquid API
1. Follow Hyperliquid documentation
2. Copy your:
   - API Key
   - API Secret

### Step 2: Set Environment Variables

#### Option A: Using .env file (Recommended)
1. Copy the example configuration:
   ```bash
   cp .env.example .env
   ```

2. Open `.env` and fill in your credentials:
   ```bash
   # KuCoin
   KUCOIN_API_KEY=your_actual_api_key_here
   KUCOIN_API_SECRET=your_actual_api_secret_here
   KUCOIN_PASSPHRASE=your_actual_passphrase_here
   KUCOIN_TESTNET=false

   # Bybit
   BYBIT_API_KEY=your_actual_api_key_here
   BYBIT_API_SECRET=your_actual_api_secret_here
   BYBIT_TESTNET=false

   # Hyperliquid
   HYPERLIQUID_API_KEY=your_actual_api_key_here
   HYPERLIQUID_API_SECRET=your_actual_api_secret_here
   HYPERLIQUID_TESTNET=true
   ```

3. Load environment variables before running:
   ```bash
   export $(cat .env | xargs)
   make run
   ```

#### Option B: Direct Environment Variables
```bash
export KUCOIN_API_KEY="your_api_key"
export KUCOIN_API_SECRET="your_api_secret"
export KUCOIN_PASSPHRASE="your_passphrase"
export BYBIT_API_KEY="your_api_key"
export BYBIT_API_SECRET="your_api_secret"
make run
```

### Step 3: Verify Credentials are Loaded

When you run the application, it will show:
```
[INFO] KuCoin credentials found
[INFO] Bybit credentials found
```

If credentials are missing, it will show:
```
[WARNING] No KuCoin credentials provided, using public token
[INFO] Running in DEMO mode with sample arbitrage data...
```

### Step 4: Run the Application

```bash
# With .env file
export $(cat .env | xargs) && make run

# Or with direct environment variables
make run
```

### Security Recommendations

⚠️ **Important Security Notes:**

1. **Never commit `.env` file to git** - Add it to `.gitignore`
2. **Use Read-Only API Keys** - Restrict permissions to minimum needed
3. **Rotate credentials regularly** - Change keys periodically
4. **Never share your API Secret** - Keep it confidential
5. **Use testnet first** - Test with testnet credentials before using live trading

### Troubleshooting

**Issue: "Running in DEMO mode" despite setting credentials**
- Check that environment variables are properly exported
- Verify API credentials are correct
- Check that exchange APIs are accessible from your network
- Try using testnet first: `KUCOIN_TESTNET=true`

**Issue: Connection timeout**
- Verify your internet connection
- Check if exchange APIs are currently accessible
- Try with fewer coins to reduce load
- Check firewall/proxy settings

**Issue: Authentication failed**
- Verify API key, secret, and passphrase are correct
- Ensure API key has required permissions
- Check if API key is still valid (may need regeneration)

## Monitoring Real Arbitrage

Once credentials are set up and the application connects to real exchanges, you'll see:
- **Real-time price data** from each exchange
- **Actual arbitrage opportunities** between exchanges
- **Live profit calculations** based on real spreads

Happy arbitraging! 🚀
