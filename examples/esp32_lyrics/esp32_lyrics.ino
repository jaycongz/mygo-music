// Arduino ESP32 + ArduinoJson 7. Keep Wi-Fi credentials and the API key local.
#include <WiFi.h>
#include <HTTPClient.h>
#include <ArduinoJson.h>

const char *wifiName = "YOUR_WIFI";
const char *wifiPassword = "YOUR_PASSWORD";
const char *endpoint = "PASTE_API_LINK_HERE";

void setup() {
  Serial.begin(115200);
  WiFi.mode(WIFI_STA);
  WiFi.setAutoReconnect(true);
  WiFi.begin(wifiName, wifiPassword);
}

void loop() {
  if (WiFi.status() != WL_CONNECTED) {
    delay(1000);
    return;
  }
  WiFiClient socket;
  HTTPClient http;
  http.setConnectTimeout(1500);
  http.setTimeout(1500);
  if (!http.begin(socket, endpoint)) {
    delay(2000);
    return;
  }
  int status = http.GET();
  if (status == HTTP_CODE_OK) {
    JsonDocument doc;
    auto err = deserializeJson(doc, http.getString());
    if (!err) {
      const char *line = doc["lyric"] | "";
      const char *title = doc["title"] | "";
      Serial.printf("%s  %ld ms  %s\n", doc["playing"].as<bool>() ? ">" : "||",
                    doc["position_ms"].as<long>(), *line ? line : title);
    }
  } else {
    Serial.printf("HTTP %d\n", status);
  }
  http.end();
  delay(status == HTTP_CODE_OK ? 300 : 2000);
}
