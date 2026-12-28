public class LimitCheck {
    public static boolean allowed(double amount, double dailyTotal, double limit) {
        if (amount <= 0) {
            return false;
        }
        return dailyTotal + amount <= limit;
    }

    public static void main(String[] args) {
        double amount = args.length > 0 ? Double.parseDouble(args[0]) : 0;
        System.out.println(allowed(amount, 0, 10000));
    }
}
